/*
 * Copyright (C) 2026 shenmo <shenmo@spark-app.store>
 *
 * This program is free software: you can redistribute it and/or modify
 * it under the terms of the GNU General Public License as published by
 * the Free Software Foundation, either version 3 of the License, or
 * any later version.
 *
 * This program is distributed in the hope that it will be useful,
 * but WITHOUT ANY WARRANTY; without even the implied warranty of
 * MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
 * GNU General Public License for more details.
 *
 * You should have received a copy of the GNU General Public License
 * along with this program.  If not, see <http://www.gnu.org/licenses/>.
 */

package power

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	waylandIdleHelperName         = "dde-wayland-idle"
	waylandDpmsHelperName         = "dde-wayland-dpms"
	waylandActiveWindowHelperName = "dde-wayland-active-window"
)

// State bits from zwlr_foreign_toplevel_handle_v1.state, as printed by
// dde-wayland-active-window --all.
const (
	waylandToplevelStateActivated  uint32 = 1 << 2
	waylandToplevelStateFullscreen uint32 = 1 << 3
)

var waylandHelperDir = "/usr/lib/deepin-daemon"

func isWaylandSession() bool {
	return os.Getenv("WAYLAND_DISPLAY") != "" ||
		strings.EqualFold(os.Getenv("XDG_SESSION_TYPE"), "wayland")
}

func findWaylandHelper(name string) string {
	if dir := os.Getenv("DDE_WAYLAND_HELPER_DIR"); dir != "" {
		candidate := filepath.Join(dir, name)
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate
		}
	}

	if exe, err := os.Executable(); err == nil {
		candidate := filepath.Join(filepath.Dir(exe), name)
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate
		}
	}

	candidate := filepath.Join(waylandHelperDir, name)
	if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
		return candidate
	}
	return ""
}

func runWaylandDpmsHelper(mode string) error {
	helper := findWaylandHelper(waylandDpmsHelperName)
	if helper == "" {
		return fmt.Errorf("%s not found", waylandDpmsHelperName)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, helper, mode)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %s failed: %v: %s", waylandDpmsHelperName, mode,
			err, strings.TrimSpace(string(out)))
	}
	return nil
}

func runWaylandActiveWindowHelper() ([]string, error) {
	helper := findWaylandHelper(waylandActiveWindowHelperName)
	if helper == "" {
		return nil, fmt.Errorf("%s not found", waylandActiveWindowHelperName)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, helper, "--all")
	out, err := cmd.Output()
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			return nil, fmt.Errorf("%v: %s", err,
				strings.TrimSpace(string(exitErr.Stderr)))
		}
		return nil, err
	}

	return parseWaylandActiveWindowOutput(out), nil
}

// parseWaylandActiveWindowOutput extracts the app_id of every activated
// fullscreen toplevel from `dde-wayland-active-window --all` output. It keeps
// an empty app_id: a fullscreen window without one still counts.
func parseWaylandActiveWindowOutput(out []byte) []string {
	var appIDs []string
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSuffix(line, "\r")
		if line == "" {
			continue
		}
		sep := strings.LastIndexByte(line, '\t')
		if sep < 0 {
			continue
		}
		states, err := strconv.ParseUint(
			strings.TrimSpace(line[sep+1:]), 10, 32)
		if err != nil {
			continue
		}
		if uint32(states)&waylandToplevelStateActivated == 0 ||
			uint32(states)&waylandToplevelStateFullscreen == 0 {
			continue
		}
		appIDs = append(appIDs, line[:sep])
	}
	return appIDs
}

// shouldPreventIdleWayland reports whether any activated fullscreen toplevel
// exists. The app_id is not filtered: every fullscreen app counts.
func (psp *powerSavePlan) shouldPreventIdleWayland() (bool, error) {
	if !psp.manager.settings.GetBoolean(settingKeyFullScreenWorkaroundEnabled) {
		return false, nil
	}

	appIDs, err := runWaylandActiveWindowHelper()
	if err != nil {
		logger.Debug("wayland active window helper:", err)
		return false, nil
	}

	if len(appIDs) > 0 {
		logger.Debugf("active fullscreen toplevels: %d", len(appIDs))
		return true, nil
	}
	return false, nil
}

// SetIdleInhibited is called by the org.freedesktop.ScreenSaver service
// owner when a client holds an Inhibit cookie. It suppresses the Wayland
// idle watcher until the last inhibitor is released.
func (psp *powerSavePlan) SetIdleInhibited(inhibited bool) {
	if !isWaylandSession() {
		return
	}

	psp.idleInhibitMu.Lock()
	defer psp.idleInhibitMu.Unlock()

	psp.mu.Lock()
	if psp.idleInhibited == inhibited {
		psp.mu.Unlock()
		return
	}
	oldInhibited := psp.idleInhibitionActiveLocked()
	psp.idleInhibited = inhibited
	newInhibited := psp.idleInhibitionActiveLocked()
	timeout := psp.screenSaverTimeout
	psp.mu.Unlock()

	if oldInhibited == newInhibited {
		return
	}
	psp.applyIdleInhibition(newInhibited, timeout)
}

// applyIdleInhibition starts or stops the Wayland idle watcher according to
// the effective (post lock-state) inhibition. The caller must hold
// idleInhibitMu, and must not hold psp.mu.
func (psp *powerSavePlan) applyIdleInhibition(inhibited bool, timeout int32) {
	if !isWaylandSession() {
		return
	}
	if inhibited {
		if psp.waylandIdle != nil {
			psp.waylandIdle.Stop()
		}
		psp.HandleIdleOff()
		return
	}

	if psp.waylandIdle != nil && timeout > 0 {
		psp.waylandIdle.Start(timeout)
	}
}

// waylandIdleWatcher runs dde-wayland-idle for the current idle timeout.
// The helper converts Wayland's ext-idle-notify-v1 events into IDLE/RESUMED
// lines, which are forwarded to the power save plan.
type waylandIdleWatcher struct {
	mu       sync.Mutex
	seq      uint64
	cmd      *exec.Cmd
	cancel   context.CancelFunc
	onIdle   func()
	onResume func()
}

func newWaylandIdleWatcher(onIdle, onResume func()) *waylandIdleWatcher {
	return &waylandIdleWatcher{
		onIdle:   onIdle,
		onResume: onResume,
	}
}

func (w *waylandIdleWatcher) isCurrent(seq uint64) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.seq == seq
}

func (w *waylandIdleWatcher) Stop() {
	w.mu.Lock()
	w.seq++
	cancel := w.cancel
	w.cancel = nil
	w.cmd = nil
	w.mu.Unlock()

	if cancel != nil {
		cancel()
	}
}

func (w *waylandIdleWatcher) Start(timeoutSeconds int32) {
	w.Stop()
	if timeoutSeconds <= 0 {
		return
	}

	helper := findWaylandHelper(waylandIdleHelperName)
	if helper == "" {
		logger.Warningf("wayland idle helper %s not found", waylandIdleHelperName)
		return
	}

	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, helper,
		strconv.FormatInt(int64(timeoutSeconds)*1000, 10))
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		logger.Warning("failed to get wayland idle helper stdout:", err)
		return
	}
	cmd.Stderr = os.Stderr

	if err := cmd.Start(); err != nil {
		cancel()
		logger.Warning("failed to start wayland idle helper:", err)
		return
	}

	w.mu.Lock()
	w.seq++
	seq := w.seq
	w.cmd = cmd
	w.cancel = cancel
	w.mu.Unlock()

	logger.Debugf("started wayland idle helper with timeout %ds", timeoutSeconds)

	go func() {
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if !w.isCurrent(seq) {
				continue
			}

			switch line {
			case "IDLE":
				if w.onIdle != nil {
					w.onIdle()
				}
			case "RESUMED":
				if w.onResume != nil {
					w.onResume()
				}
			default:
				logger.Debugf("wayland idle helper: %s", line)
			}
		}

		if err := cmd.Wait(); err != nil {
			logger.Debugf("wayland idle helper exited: %v", err)
		}

		w.mu.Lock()
		if w.seq == seq {
			w.cmd = nil
			w.cancel = nil
		}
		w.mu.Unlock()
	}()
}
