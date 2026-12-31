package power

import (
	"errors"
	"testing"

	"pkg.deepin.io/lib/dbusutil"
)

func TestUpdateMains(t *testing.T) {
	// A service with no exported objects needs no live D-Bus connection.
	m := &Manager{service: dbusutil.NewService(nil), PowerSavingModeAuto: true}
	offline := powerSources{hasBattery: true, hasInput: true}
	online := powerSources{hasBattery: true, hasInput: true, online: true}
	unknown := powerSources{hasBattery: true, hasInput: true, err: errors.New("read failed")}
	for _, step := range []struct {
		name               string
		sources            powerSources
		onBattery, changed bool
	}{
		{"boot on battery", offline, true, true},
		{"bad read while unplugged", unknown, true, false},
		{"plug USB-C", online, false, true},
		{"second input online", online, false, false},
		{"first input removed", online, false, false},
		{"bad read while plugged in", unknown, false, false},
		{"last input offline", offline, true, true},
		{"duplicate event", offline, true, false},
		{"plug again", online, false, true},
		{"no inputs and no evidence of discharge", powerSources{hasBattery: true}, false, false},
		{"last hotplug input removed", powerSources{hasBattery: true, discharging: true}, true, true},
		{"empty battery slot", powerSources{hasInput: true}, false, true},
		{"desktop", powerSources{}, false, false},
	} {
		changed := m.updateMains(step.sources)
		if changed != step.changed || m.OnBattery != step.onBattery || m.PowerSavingModeEnabled != step.onBattery {
			t.Errorf("%s: changed=%t, OnBattery=%t, automatic saving=%t, want changed=%t and both states=%t",
				step.name, changed, m.OnBattery, m.PowerSavingModeEnabled, step.changed, step.onBattery)
		}
	}
	m.PowerSavingModeAuto = false
	m.updateMains(offline)
	if m.PowerSavingModeEnabled {
		t.Error("manual power saving setting was changed")
	}
}
