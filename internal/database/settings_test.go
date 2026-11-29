package database

import (
	"context"
	"testing"
)

func TestUpdateSettings(t *testing.T) {
	ctx := context.Background()
	_, store := testStore(t)
	talk, dark, on := "talk", "dark", true
	s, err := store.UpdateSettings(ctx, SettingsUpdate{VoiceMode: &talk, Theme: &dark, Headphones: &on})
	if err != nil {
		t.Fatal(err)
	}
	// Fields left out keep their values.
	off := false
	if s, err = store.UpdateSettings(ctx, SettingsUpdate{ReadAloud: &off}); err != nil {
		t.Fatal(err)
	}
	got, err := store.Settings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.Theme != s.Theme || got.VoiceMode == nil || *got.VoiceMode != "talk" || got.Theme != "dark" || !got.Headphones || got.ReadAloud {
		t.Errorf("settings = %+v", got)
	}
	bad := "purple"
	if _, err := store.UpdateSettings(ctx, SettingsUpdate{Theme: &bad}); err == nil {
		t.Error("the database accepted an unknown theme")
	}
}
