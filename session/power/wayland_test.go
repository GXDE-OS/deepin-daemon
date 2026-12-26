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
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWaylandIdleWatcher(t *testing.T) {
	dir := t.TempDir()
	helper := filepath.Join(dir, waylandIdleHelperName)
	script := "#!/bin/sh\n" +
		"sleep 0.2\n" +
		"printf 'IDLE\\n'\n" +
		"sleep 0.2\n" +
		"printf 'RESUMED\\n'\n" +
		"sleep 5\n"
	if err := os.WriteFile(helper, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}

	oldDir := waylandHelperDir
	waylandHelperDir = dir
	defer func() {
		waylandHelperDir = oldDir
	}()

	idle := make(chan struct{}, 1)
	resumed := make(chan struct{}, 1)
	watcher := newWaylandIdleWatcher(
		func() {
			select {
			case idle <- struct{}{}:
			default:
			}
		},
		func() {
			select {
			case resumed <- struct{}{}:
			default:
			}
		})
	watcher.Start(1)
	defer watcher.Stop()

	select {
	case <-idle:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for the idle event")
	}

	select {
	case <-resumed:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for the resume event")
	}
}

func TestWaylandAppMatches(t *testing.T) {
	tests := []struct {
		appID   string
		pattern string
		want    bool
	}{
		{"firefox", "firefox", true},
		{"Google-chrome", "chrome", true},
		{"chromium", "chrome", true},
		{"gxde-movie", "gxde-movie", true},
		{"deepin-movie", "gxde-movie", true},
		{"libreoffice-impress", "soffice", true},
		{"wps", "wpp", true},
		{"gxde-terminal", "firefox", false},
		{"something", "", false},
	}

	for _, tt := range tests {
		if got := waylandAppMatches(tt.appID, tt.pattern); got != tt.want {
			t.Errorf("waylandAppMatches(%q, %q) = %v, want %v",
				tt.appID, tt.pattern, got, tt.want)
		}
	}
}

func TestIdleInhibitionSessionLockOverride(t *testing.T) {
	t.Setenv("WAYLAND_DISPLAY", "wayland-test")

	psp := &powerSavePlan{}
	active := func() bool {
		psp.mu.Lock()
		defer psp.mu.Unlock()
		return psp.idleInhibitionActiveLocked()
	}

	psp.SetIdleInhibited(true)
	if !active() {
		t.Fatal("client inhibitor should be active while unlocked")
	}

	psp.setSessionLocked(true)
	if active() {
		t.Fatal("client inhibitor should be ignored while locked")
	}

	psp.setSessionLocked(false)
	if !active() {
		t.Fatal("client inhibitor should be restored after unlock")
	}

	psp.SetIdleInhibited(false)
	if active() {
		t.Fatal("released client inhibitor should not be active")
	}

	psp.setSessionLocked(true)
	psp.SetIdleInhibited(true)
	if active() {
		t.Fatal("new inhibitor should be ignored while locked")
	}

	psp.setSessionLocked(false)
	if !active() {
		t.Fatal("inhibitor held across unlock should become active again")
	}
}

func TestDoLockSkipsWhenSessionLocked(t *testing.T) {
	m := &Manager{}
	m.setPowerSavePlan(&powerSavePlan{sessionLocked: true})
	// If the guard is missing, doLock dereferences the nil helper and panics.
	m.doLock()
}

func TestUpdateLockTaskIndependentOfScreenBlack(t *testing.T) {
	t.Setenv("WAYLAND_DISPLAY", "wayland-test")

	psp := &powerSavePlan{}

	// Lock after screen black: both tasks must run, and screenBlack keeps
	// handling the lock when ScreenBlackLock is enabled.
	psp.Update(0, 300, 600, 900)
	if psp.lockCoversScreenBlack.Load() {
		t.Fatal("lock later than screen black should not cover it")
	}
	for _, task := range psp.metaTasks {
		if task.ignore {
			t.Fatalf("task %s should not be ignored", task.name)
		}
	}

	// Lock before screen black: the lock task covers the idle lock and
	// screenBlack must not send a second RequestLock.
	psp.Update(0, 600, 300, 900)
	if !psp.lockCoversScreenBlack.Load() {
		t.Fatal("lock before screen black should cover it")
	}

	// Never lock on idle: screen black still locks when the setting is on.
	psp.Update(0, 300, 0, 900)
	if psp.lockCoversScreenBlack.Load() {
		t.Fatal("a disabled lock task must not cover screen black")
	}

	// Suspend happens before the lock task, so the lock task is ignored.
	psp.Update(0, 300, 900, 60)
	if psp.lockCoversScreenBlack.Load() {
		t.Fatal("an ignored lock task must not cover screen black")
	}
}
