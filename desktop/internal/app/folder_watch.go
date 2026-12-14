package app

import (
	"context"
	"path/filepath"
	"time"

	"nexus/desktop/internal/nexusapi"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

type projectWatch struct {
	cancel  context.CancelFunc
	watcher *mygo.FileWatcher
}

var ignoredWatchDirs = map[string]bool{
	".git": true, ".hg": true, ".svn": true,
	"node_modules": true, "vendor": true,
	"dist": true, "build": true, "target": true,
	".next": true, ".nuxt": true, ".cache": true,
	"coverage": true, "tmp": true, "temp": true,
}

// ignoreProjectPath keeps a watch out of dependency/build trees and VCS
// metadata. Files are not ignored: the UI only needs to know the folder
// changed, and the user decides what to do next.
func ignoreProjectPath(path string, isDir bool) bool {
	if !isDir {
		return false
	}
	return ignoredWatchDirs[filepath.Base(path)]
}

func (a *App) startProjectWatch(project nexusapi.Project) error {
	if project.Path == "" {
		return nil
	}
	a.watchMu.Lock()
	if a.watches == nil {
		a.watches = map[string]*projectWatch{}
	}
	if _, ok := a.watches[project.ID]; ok {
		a.watchMu.Unlock()
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	watcher, err := mygo.WatchFiles(ctx, project.Path, mygo.FileWatchOptions{
		Recursive: true,
		Debounce:  600 * time.Millisecond,
		MaxDelay:  4 * time.Second,
		Ignore:    ignoreProjectPath,
	})
	if err != nil {
		cancel()
		a.watchMu.Unlock()
		a.post(func(st *state) {
			if st.projectWatchErrors == nil {
				st.projectWatchErrors = map[string]string{}
			}
			st.projectWatchErrors[project.ID] = err.Error()
		})
		return err
	}
	a.watches[project.ID] = &projectWatch{cancel: cancel, watcher: watcher}
	a.watchMu.Unlock()
	a.post(func(st *state) {
		if st.projectWatchErrors != nil {
			delete(st.projectWatchErrors, project.ID)
		}
	})
	go a.consumeProjectWatch(ctx, project.ID, project.Name, watcher)
	return nil
}

func (a *App) consumeProjectWatch(ctx context.Context, projectID, projectName string, watcher *mygo.FileWatcher) {
	defer watcher.Close()
	for {
		events, err := watcher.Next(ctx)
		if err != nil {
			if ctx.Err() == nil {
				a.post(func(st *state) {
					if st.projectWatchErrors == nil {
						st.projectWatchErrors = map[string]string{}
					}
					st.projectWatchErrors[projectID] = err.Error()
				})
			}
			return
		}
		if len(events) == 0 {
			continue
		}
		a.post(func(st *state) {
			if st.projectChanges == nil {
				st.projectChanges = map[string]bool{}
			}
			st.projectChanges[projectID] = true
			if st.projectWatchErrors != nil {
				delete(st.projectWatchErrors, projectID)
			}
			st.notice = "Cambios detectados en " + projectName + "; la carpeta cambió."
		})
	}
}

func (a *App) stopProjectWatch(projectID string) {
	a.watchMu.Lock()
	watch, ok := a.watches[projectID]
	if ok {
		delete(a.watches, projectID)
	}
	a.watchMu.Unlock()
	if ok {
		watch.cancel()
	}
}

func (a *App) startEnabledProjectWatches(projects []nexusapi.Project) {
	settings := a.currentSettings()
	for _, project := range projects {
		if settings.WatchedProjects[project.ID] {
			_ = a.startProjectWatch(project)
		}
	}
}

func (a *App) toggleProjectWatch(project nexusapi.Project) {
	st := a.snapshot()
	enabled := !st.watchedProjects[project.ID]
	if enabled {
		if err := a.startProjectWatch(project); err != nil {
			a.post(func(s *state) { s.err = "No pude vigilar la carpeta: " + err.Error() })
			return
		}
	} else {
		a.stopProjectWatch(project.ID)
	}

	settings := a.currentSettings()
	settings.WatchedProjects = cloneWatchedProjects(settings.WatchedProjects)
	if settings.WatchedProjects == nil && enabled {
		settings.WatchedProjects = map[string]bool{}
	}
	if enabled {
		settings.WatchedProjects[project.ID] = true
	} else {
		delete(settings.WatchedProjects, project.ID)
	}
	if err := a.store.Save(settings); err != nil {
		if enabled {
			a.stopProjectWatch(project.ID)
		}
		a.post(func(s *state) { s.err = "No pude guardar la vigilancia: " + err.Error() })
		return
	}
	a.settingsMu.Lock()
	a.settings = settings
	a.settingsMu.Unlock()
	a.post(func(s *state) {
		if s.watchedProjects == nil {
			s.watchedProjects = map[string]bool{}
		}
		if enabled {
			s.watchedProjects[project.ID] = true
			s.notice = "Vigilando " + project.Name + ". No se ejecuta nada solo: solo se marca cuando cambia."
		} else {
			delete(s.watchedProjects, project.ID)
			s.notice = "Dejé de vigilar " + project.Name + "."
		}
	})
}

func (a *App) clearProjectChanges(projectID string) {
	a.post(func(st *state) {
		delete(st.projectChanges, projectID)
	})
}

func (a *App) analyzeProjectBrief(project nexusapi.Project) {
	if a.snapshot().projectBriefLoad {
		return
	}
	a.post(func(st *state) {
		st.projectBriefID, st.projectBrief, st.projectBriefLoad, st.err = project.ID, nil, true, ""
	})
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		brief, err := a.client.AnalyzeProject(ctx, project.Path)
		a.post(func(st *state) {
			st.projectBriefLoad = false
			if err != nil {
				st.err = "No pude analizar la carpeta: " + err.Error()
				return
			}
			st.projectBrief, st.projectBriefID = &brief, project.ID
		})
	}()
}

func (a *App) applyProjectBrief(project nexusapi.Project) {
	st := a.snapshot()
	if st.projectBrief == nil || st.projectBriefID != project.ID || st.busy {
		return
	}
	brief := *st.projectBrief
	a.post(func(st *state) { st.busy, st.err = true, "" })
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		updated, err := a.client.UpdateProject(ctx, project.ID, project.Name, brief.Description)
		a.post(func(st *state) {
			st.busy = false
			if err != nil {
				st.err = "No pude actualizar el brief: " + err.Error()
				return
			}
			st.detail.Project = updated
			for i := range st.projects {
				if st.projects[i].ID == updated.ID {
					st.projects[i] = updated
					break
				}
			}
			st.projectBrief, st.projectBriefID, st.projectBriefLoad = nil, "", false
			delete(st.projectChanges, project.ID)
			st.notice = "Brief actualizado desde la carpeta."
		})
	}()
}

func (a *App) hasProjectChanges(st state, projectID string) bool {
	return st.projectChanges[projectID]
}

func (a *App) projectWatchPanel(project nexusapi.Project, st state) {
	changed := st.projectChanges[project.ID]
	watchErr := st.projectWatchErrors[project.ID]
	preview := st.projectBriefID == project.ID && st.projectBrief != nil
	loading := st.projectBriefID == project.ID && st.projectBriefLoad
	if !changed && watchErr == "" && !preview && !loading {
		return
	}
	ui.Column().Style(card).Children(func() {
		if changed {
			ui.Row().Style(rowGap).Children(func() {
				ui.Text("Cambios detectados en la carpeta.").Style(body)
				ui.Button("Marcar como visto").OnClick(func() { a.clearProjectChanges(project.ID) })
				if !preview && !loading {
					ui.PrimaryButton("Analizar carpeta").OnClick(func() { a.analyzeProjectBrief(project) })
				}
			})
		}
		if loading {
			ui.Text("Analizando carpeta…").Style(muted)
		}
		if preview {
			ui.Row().Style(rowGap).Children(func() {
				ui.Text("Preview del brief: " + briefPreview(*st.projectBrief)).Style(small)
				ui.Button("Descartar").OnClick(func() {
					a.post(func(s *state) { s.projectBrief, s.projectBriefID, s.projectBriefLoad = nil, "", false })
				})
				ui.PrimaryButton("Aplicar brief").Disabled(st.busy).OnClick(func() { a.applyProjectBrief(project) })
			})
		}
		if watchErr != "" {
			ui.Text("Vigilancia: " + watchErr).Style(small)
		}
	})
}
