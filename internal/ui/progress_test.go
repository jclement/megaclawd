package ui

import (
	"testing"
)

func TestRandomFlair(t *testing.T) {
	got := RandomFlair()
	if got == "" {
		t.Error("RandomFlair() returned empty string")
	}
}
