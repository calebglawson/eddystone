package handlers

import (
	"encoding/json"
	"testing"

	"eddystone/internal/database"
)

func TestValidSettings(t *testing.T) {
	for body, ok := range map[string]bool{
		`{"theme":"dark","voice_mode":"talk","headphones":true}`: true,
		`{"voice":"af_heart","read_aloud":false}`:                true,
		`{"theme":"purple"}`:                                     false,
		`{"voice_mode":"shout"}`:                                 false,
		`{"time_zone":"America/Denver"}`:                         true,
		`{"time_zone":"Mars/Olympus"}`:                           false,
		`{"time_zone":"Local"}`:                                  false,
		`{"session_check_in_minutes":0}`:                         true,
		`{"session_check_in_minutes":45}`:                        true,
		`{"session_check_in_minutes":5}`:                         false,
	} {
		var u database.SettingsUpdate
		if err := json.Unmarshal([]byte(body), &u); err != nil {
			t.Fatal(err)
		}
		if got := validSettings(u) == ""; got != ok {
			t.Errorf("%s: valid = %v, want %v", body, got, ok)
		}
	}
}
