package main

import "testing"

func TestQbitTaskID(t *testing.T) {
	tests := []struct{ hash, want string }{
		{"", "qbit-unknown"},
		{"A", "qbit-a"},
		{"0123456789abcdef", "qbit-0123456789ab"},
	}
	for _, tt := range tests {
		if got := qbitTaskID(tt.hash); got != tt.want {
			t.Errorf("qbitTaskID(%q) = %q, want %q", tt.hash, got, tt.want)
		}
	}
}

func TestQbitReadyForImport(t *testing.T) {
	for _, state := range []string{"uploading", "stalledUP", "pausedUP", "forcedUP", "queuedUP", "pausedDL", "queuedDL", "stoppedUP", "paused", "stopped"} {
		if !qbitReadyForImport(1, state) {
			t.Errorf("expected %q to be import-ready", state)
		}
	}
	for _, tc := range []struct{ progress float64; state string }{
		{0.99, "uploading"}, {1, "checkingUP"}, {1, "checkingDL"},
		{1, "downloading"}, {1, "stalledDL"}, {1, "forcedDL"}, {1, "checkingResumeData"}, {1, "moving"}, {1, "error"}, {1, "missingFiles"},
	} {
		if qbitReadyForImport(tc.progress, tc.state) {
			t.Errorf("unexpected import-ready: progress=%v state=%q", tc.progress, tc.state)
		}
	}
}
