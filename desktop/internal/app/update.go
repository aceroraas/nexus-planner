package app

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/egoist/mygo"
)

// suiteVersion is the desktop build's suite version (mygo.json at build
// time), which must match the daemon and web UI of the same release.
func daemonVersionLabel(v string) string {
	if v == "" || v == "dev" {
		return "dev"
	}
	return v
}

func suiteVersion() string {
	v := mygo.App.Version()
	if v == "" || v == "0.0.0" {
		return "dev"
	}
	return v
}

// checkForUpdate asks the signed update feed for a newer suite. It is
// best effort at startup and explicit from Ajustes.
func (a *App) checkForUpdate() {
	a.checkForUpdateWith(true)
}

func (a *App) checkForUpdateQuiet() {
	a.checkForUpdateWith(false)
}

func (a *App) checkForUpdateWith(report bool) {
	if !mygo.Updater.Enabled() {
		if report {
			a.post(func(st *state) {
				st.updateErr = "Auto-update no está disponible en esta compilación o instalación. Actualizá con el instalador de la suite."
			})
		}
		return
	}
	if st := a.snapshot(); st.updateChecking || st.updateInstalling {
		return
	}
	a.post(func(st *state) {
		st.updateChecking, st.updateErr = true, ""
		st.updateAvailable, st.updateNotes = "", ""
	})
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		up, err := mygo.Updater.Check(ctx)
		a.post(func(st *state) {
			st.updateChecking = false
			if err != nil {
				st.updateErr = err.Error()
				return
			}
			if up == nil {
				return
			}
			st.updateAvailable, st.updateNotes = up.Version, up.Notes
		})
		if err == nil && up != nil {
			a.updateMu.Lock()
			a.pendingUpdate = up
			a.updateMu.Unlock()
		}
	}()
}

// installUpdate stops the suite daemon, installs the signed archive,
// restarts the daemon and relaunches the desktop. Data lives outside the
// app directory, so it is never replaced.
func (a *App) installUpdate() {
	a.updateMu.Lock()
	up := a.pendingUpdate
	a.updateMu.Unlock()
	if up == nil {
		a.checkForUpdate()
		return
	}
	if st := a.snapshot(); st.updateInstalling {
		return
	}
	a.post(func(st *state) {
		st.updateInstalling, st.updateErr, st.updateProgress = true, "", 0
	})
	go func() {
		if err := a.backupDataForUpdate(); err != nil {
			a.post(func(st *state) {
				st.updateInstalling = false
				st.updateErr = "No pude respaldar los datos: " + err.Error()
			})
			return
		}
		if err := a.stopDaemonForUpdate(); err != nil {
			a.post(func(st *state) {
				st.updateInstalling = false
				st.updateErr = "No pude detener nexusd para actualizar: " + err.Error()
			})
			a.startDaemonAfterUpdate()
			return
		}
		err := up.Install(context.Background(), func(done, total int64) {
			pct := 0
			if total > 0 {
				pct = int(done * 100 / total)
			}
			a.post(func(st *state) { st.updateProgress = pct })
		})
		if err != nil {
			a.post(func(st *state) {
				st.updateInstalling = false
				st.updateErr = "No pude instalar la actualización: " + err.Error()
			})
			a.startDaemonAfterUpdate()
			return
		}
		a.startDaemonAfterUpdate()
		mygo.App.Relaunch()
	}()
}

// backupDataForUpdate copies the database and master key beside the data,
// so a broken migration can be recovered by hand.
func (a *App) backupDataForUpdate() error {
	dir := a.currentSettings().effectiveDataDir()
	if dir == "" {
		return nil
	}
	backup := filepath.Join(dir, "backups", "update-"+time.Now().UTC().Format("20060102-150405"))
	if err := os.MkdirAll(backup, 0o700); err != nil {
		return err
	}
	for _, name := range []string{"nexus.db", "master.key", "nexusd.env"} {
		src := filepath.Join(dir, name)
		if _, err := os.Stat(src); err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return err
		}
		if err := copyFile(src, filepath.Join(backup, name)); err != nil {
			return err
		}
	}
	if err := copyDir(filepath.Join(dir, "attachments"), filepath.Join(backup, "attachments")); err != nil {
		return err
	}
	return nil
}

func copyDir(src, dst string) error {
	info, err := os.Stat(src)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if !info.IsDir() {
		return nil
	}
	if err := os.MkdirAll(dst, 0o700); err != nil {
		return err
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		if err := copyFile(filepath.Join(src, entry.Name()), filepath.Join(dst, entry.Name())); err != nil {
			return err
		}
	}
	return nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// stopDaemonForUpdate stops the user service when present, then asks the
// running daemon to quit gracefully, and finally terminates the child this
// desktop started, if any.
func (a *App) stopDaemonForUpdate() error {
	stopSuiteDaemon()
	deadline := time.Now().Add(12 * time.Second)
	for time.Now().Before(deadline) {
		result, _ := a.probeDaemon()
		if result == probeOffline {
			a.daemon.terminateChild()
			return nil
		}
		if result == probeUnauthorized {
			break // no credentials: only a child we own can stop it
		}
		if result == probeHealthy {
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			_ = a.client.Shutdown(ctx)
			cancel()
		}
		time.Sleep(250 * time.Millisecond)
	}
	a.daemon.terminateChild()
	for i := 0; i < 20; i++ {
		if result, _ := a.probeDaemon(); result == probeOffline {
			return nil
		}
		time.Sleep(250 * time.Millisecond)
	}
	return fmt.Errorf("nexusd sigue respondiendo en %s", a.client.BaseURL())
}

func (a *App) probeDaemon() (probeResult, string) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return probeClient(a.client)(ctx)
}

// startDaemonAfterUpdate starts the user service, or falls back to the
// desktop's normal discovery of the freshly installed binary.
func (a *App) startDaemonAfterUpdate() {
	if startSuiteDaemon() {
		// The service owns the new daemon: never start a second one while
		// systemd/schtasks is bringing it up.
		for i := 0; i < 60; i++ {
			if result, _ := a.probeDaemon(); result == probeHealthy {
				return
			}
			time.Sleep(500 * time.Millisecond)
		}
		return
	}
	_, _ = a.ensureDaemonRunning()
}
