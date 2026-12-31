package power

import (
	"time"

	"pkg.deepin.io/dde/api/powersupply"
	"pkg.deepin.io/gir/gudev-1.0"
)

type powerSources struct {
	hasBattery, discharging bool
	hasInput, online        bool
	err                     error
}

func readPowerSources(devices []*gudev.Device) (s powerSources) {
	s.hasInput, s.online, s.err = powersupply.ACOnlineFromDevices(devices)
	for _, dev := range devices {
		if powersupply.IsSystemBattery(dev) && dev.GetSysfsAttr("present") != "0" {
			s.hasBattery = true
			if !s.hasInput && dev.GetSysfsAttr("status") == "Discharging" {
				s.discharging = true
			}
		}
	}
	return s
}

// updateMains commits one result per snapshot, including automatic power saving.
func (m *Manager) updateMains(s powerSources) bool {
	if s.err != nil {
		logger.Warning("cannot determine external power: ", s.err)
		return false
	}
	// An input may disappear entirely on unplug. With no input devices,
	// only a discharging battery confirms that we switched to battery power.
	if s.hasBattery && !s.hasInput && !s.discharging {
		return false
	}
	onBattery := s.hasBattery && !s.online
	m.PropsMu.Lock()
	defer m.PropsMu.Unlock()
	changed := m.setPropOnBattery(onBattery)
	if m.PowerSavingModeAuto {
		m.setPropPowerSavingModeEnabled(onBattery)
	}
	return changed
}

// Serialize enumeration and commit so a slower, older snapshot cannot win.
func (m *Manager) refreshMainsLocked() bool {
	if m.gudevClient == nil {
		return false
	}
	devices := powersupply.GetDevices(m.gudevClient)
	s := readPowerSources(devices)
	for _, dev := range devices {
		dev.Unref()
	}
	return m.updateMains(s)
}

func (m *Manager) queueMainsRefresh() {
	m.mainsMu.Lock()
	defer m.mainsMu.Unlock()
	if m.gudevClient == nil || m.mainsTimer != nil {
		return
	}
	// Coalesce events from the adapter, the USB controller and the battery.
	m.mainsTimer = time.AfterFunc(150*time.Millisecond, func() {
		m.mainsMu.Lock()
		defer m.mainsMu.Unlock()
		m.mainsTimer = nil
		if m.refreshMainsLocked() {
			// Battery firmware can lag behind the adapter transition.
			time.AfterFunc(time.Second, m.refreshBatteries)
			time.AfterFunc(3*time.Second, m.refreshBatteries)
		} else if m.gudevClient != nil {
			// The USB event can precede an otherwise silent ACPI update.
			// Retry once, including when the first reading failed.
			time.AfterFunc(time.Second, func() { m.RefreshMains() })
		}
	})
}

func (m *Manager) pollMains() {
	m.mainsMu.Lock()
	defer m.mainsMu.Unlock()
	if m.gudevClient != nil {
		m.refreshMainsLocked()
		m.pollTimer.Reset(2 * time.Second)
	}
}
