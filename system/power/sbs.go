// SPDX-License-Identifier: GPL-3.0-or-later

package power

import (
	"math"
	"strconv"
)

// Linux drivers/acpi/sbs.c has exposed AbsoluteStateOfCharge (0x0e)
// as CAPACITY. For a worn pack this is relative to its design capacity.
// Only replace it when the raw counters distinguish it from relative SOC.
func sbsPercentage(reported float64, property func(string) string) float64 {
	if !(reported > 0 && reported < 100) || math.Trunc(reported) != reported {
		return reported
	}

	// Use one GUdev snapshot. BatteryInfo may already contain synthesized
	// values derived from CAPACITY, which cannot independently verify it.
	read := func(key string) (float64, bool) {
		n, err := strconv.ParseUint(property(key), 10, 32)
		return float64(n), err == nil && n > 0 && n < math.MaxInt32
	}
	// ACPI SBS exposes one unit family. Do not mix counters or guess if
	// the device supplies both kinds of measurements.
	hasCharge := property("POWER_SUPPLY_CHARGE_NOW") != ""
	hasEnergy := property("POWER_SUPPLY_ENERGY_NOW") != ""
	if hasCharge == hasEnergy {
		return reported
	}
	prefix := "POWER_SUPPLY_CHARGE_"
	if hasEnergy {
		prefix = "POWER_SUPPLY_ENERGY_"
	}
	now, okNow := read(prefix + "NOW")
	full, okFull := read(prefix + "FULL")
	design, okDesign := read(prefix + "FULL_DESIGN")
	if !okNow || !okFull || !okDesign || now > full || full >= design {
		return reported
	}

	// Allow one percentage point for integer rounding in either direction.
	// Prefer the reported value if both interpretations are plausible.
	relative := 100 * now / full
	absolute := 100 * now / design
	if math.Abs(reported-absolute) < 1 && relative-reported > 1 {
		return relative
	}
	return reported
}
