package imports

import (
	"strings"
	"testing"
	"time"

	"eddystone/internal/database"
)

// A chat export as the desktop app writes it: text as a string or as parts, media with
// paths into the export folder, and service messages to skip.
const chatJSON = `{"name":"Sam","type":"personal_chat","id":1,"messages":[
 {"id":1,"type":"service","date":"2026-03-01T09:00:00","actor":"Sam","action":"phone_call","text":""},
 {"id":2,"type":"message","date":"2026-03-01T21:03:11","from":"Sam","text":"are you still mad?"},
 {"id":3,"type":"message","date":"2026-03-01T21:04:00","from":"Alex","text":["not ",{"type":"bold","text":"mad"},", just tired"]},
 {"id":4,"type":"message","date":"2026-03-01T21:05:00","from":"Sam","file":"stickers/sorry.webp","thumbnail":"stickers/sorry.webp_thumb.jpg","media_type":"sticker","sticker_emoji":"🥺","text":""},
 {"id":5,"type":"message","date":"2026-03-01T21:06:00","from":"Sam","file":"stickers/anim.tgs","thumbnail":"stickers/anim.tgs_thumb.jpg","media_type":"sticker","sticker_emoji":"❤️","text":""},
 {"id":6,"type":"message","date":"2026-03-02T08:00:00","from":"Alex","photo":"photos/photo_1.jpg","width":800,"height":600,"text":"look at this"},
 {"id":7,"type":"message","date":"2026-03-02T08:01:00","from":"Alex","photo":"(File not included. Change data exporting settings to download.)","text":""},
 {"id":8,"type":"message","date":"2026-03-02T08:02:00","from":"Sam","file":"voice_messages/audio_1.ogg","media_type":"voice_message","mime_type":"audio/ogg","duration_seconds":4,"text":""},
 {"id":9,"type":"message","date":"2026-03-02T08:03:00","from":"Sam","file":"round_video_messages/file_1.mp4","thumbnail":"round_video_messages/file_1.mp4_thumb.jpg","media_type":"video_message","text":""},
 {"id":10,"type":"message","date":"2026-03-02T08:04:00","from":"Alex","file":"video_files/gif.mp4","thumbnail":"video_files/gif.mp4_thumb.jpg","media_type":"animation","text":""},
 {"id":11,"type":"message","date":"2026-03-02T08:05:00","from":null,"forwarded_from":"News","text":"breaking"},
 {"id":12,"type":"message","date":"2026-03-02T08:06:00","from":"Alex","file":"files/notes.pdf","file_name":"notes.pdf","mime_type":"application/pdf","text":""}]}`

func TestChatExport(t *testing.T) {
	if !IsChatExport(chatJSON) || IsChatExport(vibeJSON) {
		t.Fatal("chat export detection")
	}
	if ChatTitle(chatJSON) != "Sam" {
		t.Errorf("title %q", ChatTitle(chatJSON))
	}
	turns, err := ParseTranscript("result.json", chatJSON)
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, tr := range turns {
		lines = append(lines, tr.Speaker+": "+tr.Text)
	}
	want := []string{
		"Sam: are you still mad?",
		"Alex: not mad, just tired",
		"Sam: [sticker 🥺]",
		"Sam: [sticker ❤️]",
		"Alex: [photo] look at this",
		"Alex: [photo]",
		"Sam: [voice message]",
		"Sam: [video message]",
		"Alex: [GIF]",
		"Deleted account: (forwarded from News) breaking",
		"Alex: [file: notes.pdf]",
	}
	if strings.Join(lines, "\n") != strings.Join(want, "\n") {
		t.Errorf("turns:\n%s\nwant:\n%s", strings.Join(lines, "\n"), strings.Join(want, "\n"))
	}
	if turns[0].At == nil || !turns[0].At.Equal(time.Date(2026, 3, 1, 21, 3, 11, 0, time.UTC)) {
		t.Errorf("first message time %v", turns[0].At)
	}

	refs, err := ChatMediaRefs(chatJSON)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range refs {
		got = append(got, r.Kind+" "+r.Path)
	}
	wantRefs := "image stickers/sorry.webp|image stickers/anim.tgs_thumb.jpg|image photos/photo_1.jpg|audio voice_messages/audio_1.ogg|audio round_video_messages/file_1.mp4|image round_video_messages/file_1.mp4_thumb.jpg|image video_files/gif.mp4_thumb.jpg"
	if strings.Join(got, "|") != wantRefs {
		t.Errorf("refs %s", strings.Join(got, "|"))
	}

	media := map[string]database.MediaText{
		"stickers/sorry.webp":                       {Kind: "image", Text: "A cat with big pleading eyes, apologizing."},
		"photos/photo_1.jpg":                        {Kind: "image", Text: "A sunset over a lake."},
		"voice_messages/audio_1.ogg":                {Kind: "audio", Text: "I'm sorry about last night."},
		"round_video_messages/file_1.mp4":           {Kind: "audio", Text: "Call me?"},
		"round_video_messages/file_1.mp4_thumb.jpg": {Kind: "image", Text: "Sam looking worried."},
	}
	turns, _ = ParseTranscriptWithMedia("result.json", chatJSON, media)
	for i, w := range map[int]string{
		2: "[sticker: A cat with big pleading eyes, apologizing.]",
		4: "[photo: A sunset over a lake.] look at this",
		6: `[voice message: "I'm sorry about last night."]`,
		7: `[video message: "Call me?"] [shows: Sam looking worried.]`,
	} {
		if turns[i].Text != w {
			t.Errorf("turn %d = %q, want %q", i, turns[i].Text, w)
		}
	}
	if ctx := mediaContext(chatJSON)["photos/photo_1.jpg"]; !strings.HasSuffix(ctx, "Alex: [photo] look at this") || strings.Count(ctx, "\n") != 3 {
		t.Errorf("photo context %q", ctx)
	}
}

func TestDebriefFits(t *testing.T) {
	day := func(d int) *time.Time { v := time.Date(2026, 3, d, 12, 0, 0, 0, time.UTC); return &v }
	chat := func(n, days int) []Turn {
		out := make([]Turn, n)
		for i := range out {
			out[i] = Turn{Speaker: "Sam", Text: "hi", At: day(1 + i*days/max(1, n-1))}
		}
		return out
	}
	cases := []struct {
		name string
		kind database.DocumentKind
		t    []Turn
		text string
		full bool
	}{
		{"short chat", "conversation", chat(10, 1), "x", true},
		{"many messages within a week", "conversation", chat(3000, 6), "x", true},
		{"few messages over months", "conversation", chat(500, 25), "x", true},
		{"many messages over weeks", "conversation", chat(2500, 20), "x", false},
		{"too long", "transcript", nil, strings.Repeat("x", debriefMaxChars+1), false},
		{"long session", "transcript", nil, strings.Repeat("x", 60_000), true},
	}
	for _, c := range cases {
		if full, _ := debriefFits(c.kind, c.t, c.text); full != c.full {
			t.Errorf("%s: full = %v", c.name, full)
		}
	}
	text := Render([]Turn{{Speaker: "Sam", Text: "hi", At: day(1)}, {Speaker: "You", Text: "hey", At: day(1)}, {Speaker: "Sam", Text: "morning", At: day(2)}})
	if text != "— Sun 1 Mar 2026 —\nSam: hi\nYou: hey\n— Mon 2 Mar 2026 —\nSam: morning" {
		t.Errorf("render:\n%s", text)
	}
}
