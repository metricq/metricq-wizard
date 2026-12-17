package main

import (
	"strings"
	"testing"
)

func TestValidMetricName(t *testing.T) {
	for name, want := range map[string]bool{
		"a.b":                                  true,
		"elab.ariel.s0.power":                  true,
		"host.1.temp":                          true,
		"host.0cpu.temp":                       true,
		"host.12":                              true,
		"1host.temp":                           false,
		"_a.b":                                 false,
		"a":                                    false,
		"a..b":                                 false,
		"a.b.":                                 false,
		"a.-b":                                 false,
		"a.b-":                                 false,
		"a-.b":                                 false,
		"a.b-c":                                true,
		"a-b.c-d":                              true,
		"Bad-Name":                             false,
		"LZR.Cluster5.WW.Kälte":                true,
		"LZR.DLR.Racks-GH13-GH32.Wirkleistung": true,
		"LZR.IT.PDU.Strom-Phase.max":           true,
		"a.*":                                  false,
		"a.#.b":                                false,
		"a.b?c":                                false,
		"a.b c":                                false,
		"a.b/c":                                false,
		"a." + strings.Repeat("b", 253):        true,
		"a." + strings.Repeat("b", 254):        false,
		"a." + strings.Repeat("ä", 127):        false,
		"a." + strings.Repeat("ä", 126):        true,
	} {
		if got := validMetricName(name); got != want {
			t.Errorf("%q: got %v, want %v", name, got, want)
		}
	}
}
