package app

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const logLines = 250

var (
	logSecret = regexp.MustCompile(`(?i)(password|passwd|token|secret|authorization|api[_-]?key)(\s*[=:]\s*)\S+`)
	logBasic  = regexp.MustCompile(`(?i)Basic\s+[A-Za-z0-9+/=]+`)
)

func redactLog(text string) string {
	text = logBasic.ReplaceAllString(text, "Basic ***")
	return logSecret.ReplaceAllString(text, "$1$2***")
}

func (a *App) openLogs() {
	a.post(func(st *state) {
		st.screen, st.loading, st.err, st.notice = screenLogs, true, "", ""
		st.logsText, st.logsSource, st.logsErr = "", "", ""
	})
	a.loadLogs()
}

func (a *App) loadLogs() {
	a.post(func(st *state) { st.loading, st.logsErr = true, "" })
	go func() {
		source, text, err := a.readLogs()
		a.post(func(st *state) {
			if st.screen != screenLogs {
				return
			}
			st.loading = false
			st.logsSource = source
			if err != nil {
				st.logsErr = err.Error()
				return
			}
			st.logsText = redactLog(text)
		})
	}()
}

func (a *App) readLogs() (string, string, error) {
	dir := a.currentSettings().effectiveDataDir()
	if dir == "" {
		return "", "", fmt.Errorf("no pude resolver la carpeta de datos")
	}
	if runtime.GOOS == "linux" {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		active := exec.CommandContext(ctx, "systemctl", "--user", "is-active", "nexusd")
		if out, err := active.Output(); err == nil && strings.TrimSpace(string(out)) == "active" {
			journal := exec.CommandContext(ctx, "journalctl", "--user", "-u", "nexusd", "-n", fmt.Sprint(logLines), "--no-pager", "-o", "short-iso")
			data, err := journal.Output()
			if err == nil {
				return "journalctl --user -u nexusd", string(data), nil
			}
		}
	}
	path := filepath.Join(dir, "nexusd.log")
	text, err := tailFile(path, logLines)
	if err != nil {
		return path, "", fmt.Errorf("no encontré logs de nexusd en %s: %w", path, err)
	}
	return path, text, nil
}

func tailFile(path string, lines int) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	const maxBytes = 256 << 10
	start := info.Size() - maxBytes
	if start < 0 {
		start = 0
	}
	buf := make([]byte, info.Size()-start)
	if _, err := f.ReadAt(buf, start); err != nil && len(buf) == 0 {
		return "", err
	}
	all := strings.Split(strings.TrimRight(strings.ReplaceAll(string(buf), "\r\n", "\n"), "\n"), "\n")
	if lines > 0 && len(all) > lines {
		all = all[len(all)-lines:]
	}
	return strings.Join(all, "\n"), nil
}

func (a *App) logsView(st state) {
	pageHeader("DIAGNÓSTICO", "Logs", "nexusd y opencode: últimas 250 líneas. Sin terminal.", func() {
		chipSmall("Refrescar", func() { a.loadLogs() })
		if st.logsText != "" {
			chipSmall("Copiar", func() {
				if err := a.copyText(redactLog(st.logsText)); err != nil {
					a.post(func(st *state) { st.err = err.Error() })
				} else {
					a.post(func(st *state) { st.notice = "Logs copiados (secretos enmascarados)." })
				}
			})
		}
	})
	ui.Text("Fuente: " + st.logsSource).Style(smallText)
	if st.logsErr != "" {
		ui.Row().Style(s.Of(s.Padding(12), s.Radius(10), s.BorderWidth(1), s.BorderColor(colorDanger.Alpha(0.35)), s.Background(colorDanger.Alpha(0.08)))).Children(func() {
			ui.Text(st.logsErr).Style(s.Of(s.FontSize(13), s.TextColor(colorDanger)))
		})
	}
	if st.loading {
		ui.Text("Leyendo logs…").Style(mutedText)
		return
	}
	if st.logsText == "" {
		emptyState("No hay líneas para mostrar. Si nexusd corre como servicio, revisá journalctl; si lo arrancó el desktop, el archivo se crea en la carpeta de datos.", "", nil)
		return
	}
	ui.Column().Style(panelStyle).Children(func() {
		ui.Text(st.logsText).Style(s.Of(s.Font("monospace"), s.FontSize(11), s.LineHeight(1.45), s.TextColor(colorMuted), s.BreakAll(true)))
	})
	ui.Text("opencode comparte stdout/stderr con nexusd cuando lo arranca el daemon; si usás NEXUS_OPENCODE_URL externo, sus logs quedan en ese servidor.").Style(smallText)
}
