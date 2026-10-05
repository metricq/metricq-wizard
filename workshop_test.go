package main

import "testing"

func TestParseDurationNS(t *testing.T) {
	n, err := parseDurationNS("250ms")
	if err != nil || n != 250_000_000 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	if _, err := parseDurationNS("0s"); err == nil {
		t.Fatal("zero duration accepted")
	}
}

func TestValidateDatabaseIntervals(t *testing.T) {
	if err := validateDatabaseIntervals(100, 1000, 10); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ min, max, factor int64 }{{100, 99, 10}, {100, 1000, 1}, {101, 1000, 10}} {
		if err := validateDatabaseIntervals(tc.min, tc.max, tc.factor); err == nil {
			t.Fatalf("accepted invalid intervals: %+v", tc)
		}
	}
}
