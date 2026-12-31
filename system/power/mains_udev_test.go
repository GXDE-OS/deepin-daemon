package power

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"pkg.deepin.io/gir/gudev-1.0"
	"pkg.deepin.io/lib/dbusutil"
)

// Run the real GUdev enumeration against isolated sysfs devices. Re-exec is
// needed because umockdev loads its interception library at process startup.
func TestPowerSupplyEvents(t *testing.T) {
	if os.Getenv("GXDE_TEST_POWER_SUPPLIES") == "" {
		tool, err := exec.LookPath("umockdev-run")
		if err != nil {
			t.Skip("install umockdev to run the power supply integration test")
		}
		cmd := exec.Command(tool, "-d", "testdata/inputs.umockdev", "--", os.Args[0], "-test.run=^TestPowerSupplyEvents$")
		cmd.Env = append(os.Environ(), "GXDE_TEST_POWER_SUPPLIES=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("umockdev: %v\n%s", err, out)
		}
		return
	}
	root := os.Getenv("UMOCKDEV_DIR")
	if root == "" {
		t.Fatal("missing mock sysfs root")
	}
	client := gudev.NewClient([]string{"power_supply"})
	if client == nil {
		t.Fatal("failed to create GUdev client")
	}
	m := &Manager{service: dbusutil.NewService(nil), gudevClient: client}
	defer m.destroy()
	setOnline := func(input, value string) {
		t.Helper()
		path := filepath.Join(root, "sys/devices/gxde-test-"+input, "online")
		if err := os.WriteFile(path, []byte(value+"\n"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	check := func(want bool) {
		t.Helper()
		m.PropsMu.RLock()
		defer m.PropsMu.RUnlock()
		if m.OnBattery != want {
			t.Fatalf("OnBattery = %t, want %t", m.OnBattery, want)
		}
	}
	event := func(action string, want bool) {
		t.Helper()
		name := "gxde-test-usb2"
		if action == "remove" {
			// A removal notification may only have a subsystem and a path.
			name = "gxde-test-removed"
		}
		dev := client.QueryBySubsystemAndName("power_supply", name)
		if dev == nil {
			t.Fatal("missing mock USB input")
		}
		m.handleUEvent(client, action, dev)
		deadline := time.Now().Add(3 * time.Second)
		for {
			m.mainsMu.Lock()
			pending := m.mainsTimer != nil
			m.mainsMu.Unlock()
			if !pending {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("power event did not settle")
			}
			time.Sleep(10 * time.Millisecond)
		}
		check(want)
	}

	m.RefreshMains()
	check(true) // Only the peripheral is online.
	setOnline("usb2", "1")
	event("add", false)
	setOnline("mains", "1")
	setOnline("usb2", "0")
	event("change", false) // The ACPI adapter changed silently.
	setOnline("mains", "0")
	event("remove", true)
	setOnline("usb1", "1")
	m.Refresh() // Resume with no uevent.
	check(false)
}
