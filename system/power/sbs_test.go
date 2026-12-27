// SPDX-License-Identifier: GPL-3.0-or-later

package power

import (
	"math"
	"strconv"
	"testing"
)

func TestSBSPercentage(t *testing.T) {
	for _, family := range []string{"CHARGE", "ENERGY"} {
		for _, tc := range []struct {
			name              string
			reported          float64
			now, full, design string
			want              float64
		}{
			{"worn pack", 63, "4058000", "4195000", "6500000", 100.0 * 4058 / 4195},
			{"second sample", 60, "3891000", "4179000", "6500000", 100.0 * 3891 / 4179},
			{"full pack", 65, "6500", "6500", "10000", 100},
			{"already relative", 97, "4058000", "4195000", "6500000", 97},
			{"integer truncation", 98, "4137", "4179", "6500", 98},
			{"ambiguous", 50, "501", "990", "1000", 50},
			{"does not match design", 44, "400", "800", "1000", 44},
			{"new pack", 50, "500", "1000", "1000", 50},
			{"above design", 50, "500", "1050", "1000", 50},
			{"above full", 75, "750", "700", "1000", 75},
			{"empty", 0, "0", "700", "1000", 0},
			{"missing counter", 20, "", "700", "1000", 20},
			{"no design", 20, "200", "700", "", 20},
			{"zero denominator", 20, "200", "0", "1000", 20},
			{"bad denominator", 20, "200", "-1", "1000", 20},
			{"sentinel", 20, "200", "700", "4294967295", 20},
			{"invalid numeric input", 20, "200mAh", "700", "1000", 20},
			{"unrelated fractional report", 63.1, "4058", "4195", "6500", 63.1},
			{"near empty ambiguous", 1, "10", "650", "1000", 1},
			{"low", 13, "130", "650", "1000", 20},
			{"critical", 7, "65", "650", "1000", 10},
			{"one point boundary", 4, "325", "6500", "10000", 4},
			{"action", 3, "300", "6000", "10000", 5},
		} {
			t.Run(family+"/"+tc.name, func(t *testing.T) {
				prefix := "POWER_SUPPLY_" + family + "_"
				props := map[string]string{prefix + "NOW": tc.now, prefix + "FULL": tc.full, prefix + "FULL_DESIGN": tc.design}
				got := sbsPercentage(tc.reported, func(key string) string { return props[key] })
				if got != tc.want {
					t.Fatalf("got %v, want %v", got, tc.want)
				}
			})
		}
	}
}

func TestSBSKeepNormalReports(t *testing.T) {
	props := map[string]string{"POWER_SUPPLY_CHARGE_FULL_DESIGN": "10000"}
	get := func(key string) string { return props[key] }
	for _, full := range []int{3200, 6543, 9780, 10000, 10200} {
		props["POWER_SUPPLY_CHARGE_FULL"] = strconv.Itoa(full)
		for now := 0; now <= full; now++ {
			props["POWER_SUPPLY_CHARGE_NOW"] = strconv.Itoa(now)
			relative := 100 * float64(now) / float64(full)
			for _, reported := range []float64{math.Floor(relative), math.Round(relative), math.Ceil(relative)} {
				if got := sbsPercentage(reported, get); got != reported {
					t.Fatalf("%d/%d: changed %v to %v", now, full, reported, got)
				}
			}
		}
	}
}

func TestSBSDoNotMixUnits(t *testing.T) {
	props := map[string]string{"POWER_SUPPLY_CHARGE_NOW": "4058", "POWER_SUPPLY_ENERGY_FULL": "4195", "POWER_SUPPLY_ENERGY_FULL_DESIGN": "6500"}
	get := func(key string) string { return props[key] }
	if got := sbsPercentage(63, get); got != 63 {
		t.Fatalf("mixed units: %v", got)
	}
	props["POWER_SUPPLY_ENERGY_NOW"] = "4058"
	if got := sbsPercentage(63, get); got != 63 {
		t.Fatalf("conflicting families: %v", got)
	}
}
