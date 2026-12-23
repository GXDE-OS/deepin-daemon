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

	"github.com/linuxdeepin/go-dbus-factory/org.freedesktop.login1"
	"pkg.deepin.io/lib/dbusutil/proxy"
)

type sessionLockWatcher struct {
	psp     *powerSavePlan
	session *login1.Session
}

// initSessionLockWatcher follows logind's LockedHint for the session that owns
// this daemon. gxde-lock updates the hint whenever its lock surface becomes
// visible, so this also works when the locker is restarted while locked.
func (psp *powerSavePlan) initSessionLockWatcher() {
	if psp.lockWatcher != nil {
		return
	}
	if psp.manager == nil || psp.manager.helper == nil ||
		psp.manager.helper.LoginManager == nil || psp.manager.systemSigLoop == nil {
		return
	}

	sessionPath, err := psp.manager.helper.LoginManager.GetSessionByPID(0, uint32(os.Getpid()))
	if err != nil {
		logger.Warning("failed to resolve logind session for lock watcher:", err)
		return
	}
	session, err := login1.NewSession(psp.manager.systemSigLoop.Conn(), sessionPath)
	if err != nil {
		logger.Warning("failed to create logind session object for lock watcher:", err)
		return
	}

	session.InitSignalExt(psp.manager.systemSigLoop, true)
	session.LockedHint().ConnectChanged(func(hasValue, value bool) {
		if !hasValue {
			return
		}
		psp.setSessionLocked(value)
	})

	locked, err := session.LockedHint().Get(0)
	if err != nil {
		logger.Warning("failed to read logind LockedHint:", err)
	} else {
		psp.setSessionLocked(locked)
	}
	psp.lockWatcher = &sessionLockWatcher{
		psp:     psp,
		session: session,
	}
}

func (psp *powerSavePlan) destroySessionLockWatcher() {
	if psp.lockWatcher == nil {
		return
	}
	psp.lockWatcher.session.RemoveHandler(proxy.RemoveAllHandlers)
	psp.lockWatcher = nil
}
