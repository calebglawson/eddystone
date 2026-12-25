package imports

import (
	"errors"
	"strings"
	"testing"
)

// Fixtures follow Vibe's export serializers (desktop/src/lib/transcript-export.ts).
const vibeJSON = `{"title":"Session 12","direction":"ltr","transcript":[
 {"start":0.5,"stop":3,"speaker":1,"speakerName":"Dr. Lee","text":"How was your week?"},
 {"start":3,"stop":5,"speaker":2,"text":"Honestly, rough."},
 {"start":5,"stop":9,"speaker":2,"text":"My coworker missed another deadline."},
 {"start":9,"stop":12,"speaker":1,"speakerName":"Dr. Lee","text":"That sounds hard."}],
 "summary":"Vibe's own summary"}`

const vibeText = `Transcript

00:00:00 - 00:00:03 · Speaker 1
How was your week?

00:00:03 - 00:00:05 · Speaker 2
Honestly, rough.

00:00:05 - 00:00:09 · Speaker 2
My coworker missed another deadline.

00:01:30 - 00:01:33 · Speaker 1
That sounds hard.

Summary

You talked about your coworker.`

const vibeMarkdown = `# Session 12

## Transcript

**00:00:00 · Speaker 1**

How was your week?

**00:00:03 · Speaker 2**

Honestly, rough.

## Summary

Summary text.`

func TestParseTranscriptFormats(t *testing.T) {
	cases := []struct {
		name, file, content string
		want                []string // "speaker|text"
		firstStart          int
	}{
		{"json", "s.json", vibeJSON, []string{"Dr. Lee|How was your week?", "Speaker 2|Honestly, rough. My coworker missed another deadline.", "Dr. Lee|That sounds hard."}, 0},
		{"text", "s.txt", vibeText, []string{"Speaker 1|How was your week?", "Speaker 2|Honestly, rough. My coworker missed another deadline.", "Speaker 1|That sounds hard."}, 0},
		{"markdown", "s.md", vibeMarkdown, []string{"Speaker 1|How was your week?", "Speaker 2|Honestly, rough."}, 0},
		{"teams vtt", "s.vtt", "WEBVTT\n\nab12/3-0\n00:00:02.000 --> 00:00:04.000\n<v Dr. Lee>How was your week?</v>\n\n00:00:05.500 --> 00:00:07.000\n<v Sam Rivera>Busy.</v>\n\n00:00:07.000 --> 00:00:09.000\n<v Sam Rivera>Mostly <i>good</i>.</v>", []string{"Dr. Lee|How was your week?", "Sam Rivera|Busy. Mostly good."}, 2},
		{"zoom vtt", "GMT2026.transcript.vtt", "WEBVTT\n\n1\n01:00:10.120 --> 01:00:12.000\nDr. Lee: How was your week?\n\n2\n01:00:12.500 --> 01:00:14.000\nSam: Busy.\n\n3\n01:00:14.000 --> 01:00:15.000\nand tired.", []string{"Dr. Lee|How was your week?", "Sam|Busy. and tired."}, 3610},
		{"colon", "s.txt", "Therapist: How was your week?\nMe: Rough.\nStill thinking about it.\nTherapist: Tell me more.", []string{"Therapist|How was your week?", "Me|Rough. Still thinking about it.", "Therapist|Tell me more."}, -1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			turns, err := ParseTranscript(tc.file, tc.content)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, tr := range turns {
				got = append(got, tr.Speaker+"|"+tr.Text)
			}
			if strings.Join(got, "\n") != strings.Join(tc.want, "\n") {
				t.Errorf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(tc.want, "\n"))
			}
			if tc.firstStart >= 0 && (turns[0].Start == nil || *turns[0].Start != tc.firstStart) {
				t.Errorf("first start = %v", turns[0].Start)
			}
		})
	}
	turns, _ := ParseTranscript("s.txt", vibeText)
	if turns[2].Start == nil || *turns[2].Start != 90 {
		t.Errorf("timestamp 00:01:30 should be 90s, got %v", turns[2].Start)
	}
}

func TestParseTranscriptRejects(t *testing.T) {
	if _, err := ParseTranscript("s.txt", "Just a paragraph of notes.\n\nAnother paragraph."); !errors.Is(err, ErrNoSpeakers) {
		t.Errorf("unlabeled text: %v", err)
	}
	if _, err := ParseTranscript("s.json", `{"transcript":[{"text":"hi"}]}`); !errors.Is(err, ErrNoSpeakers) {
		t.Errorf("json without speakers: %v", err)
	}
	self := "Speaker 9"
	if err := Prepare("transcript", "s.json", vibeJSON, &self); err == nil || !strings.Contains(err.Error(), "Dr. Lee") {
		t.Errorf("unknown self label should list the speakers found, got %v", err)
	}
	for _, bad := range []string{"caf\xe9", "zero\x00byte"} {
		if err := Prepare("personal_note", "n.txt", bad, nil); err == nil || !strings.Contains(err.Error(), "UTF-8") {
			t.Errorf("%q: %v, want a UTF-8 error", bad, err)
		}
	}
	if err := Prepare("personal_note", "n.txt", "café", nil); err != nil {
		t.Errorf("UTF-8 note refused: %v", err)
	}
}

func TestClean(t *testing.T) {
	turns := Clean([]Turn{
		{Speaker: "Therapist", Text: "So, um, how have you been?"},
		{Speaker: "You", Text: "I I I think, uh, it's been [BLANK_AUDIO] hard."},
		{Speaker: "Therapist", Text: "Mm-hmm."},
		{Speaker: "You", Text: "Yeah. Work has been a lot."},
		{Speaker: "Therapist", Text: "Right."},
		{Speaker: "You", Text: "And my coworker too."},
		{Speaker: "Therapist", Text: "Is that okay?"},
		{Speaker: "You", Text: "No."},
	})
	var got []string
	for _, t := range turns {
		got = append(got, t.Speaker+"|"+t.Text)
	}
	want := []string{
		"Therapist|So, how have you been?",
		"You|I think, it's been hard. Yeah. Work has been a lot. And my coworker too.",
		"Therapist|Is that okay?",
		"You|No.",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestChunking(t *testing.T) {
	words := func(n int) string { return strings.TrimSpace(strings.Repeat("word ", n)) }
	chunks := ChunkTurns([]Turn{
		{Speaker: "You", Text: words(200)},
		{Speaker: "Therapist", Text: words(50)},
		{Speaker: "You", Text: words(200)}, // would exceed 300: new chunk
		{Speaker: "Therapist", Text: words(700)},
	})
	if len(chunks) != 5 {
		t.Fatalf("got %d chunks, want 5 (200+50 | 200 | 300 | 300 | 100)", len(chunks))
	}
	if chunks[0].Speaker != nil || !strings.Contains(chunks[0].Text, "\nTherapist: ") {
		t.Errorf("mixed chunk should have no single speaker and keep labels: %q", chunks[0].Text[:40])
	}
	if chunks[1].Speaker == nil || *chunks[1].Speaker != "You" {
		t.Error("single-speaker chunk should record its speaker")
	}

	md := ChunkMarkdown("# Week 1\n\nFelt anxious.\n\n## Homework\n\nWalk daily.\n\n" + words(310))
	if len(md) != 2 || !strings.HasPrefix(md[0].Text, "# Week 1\nFelt anxious.") || !strings.Contains(md[0].Text, "## Homework\nWalk daily.") {
		t.Errorf("markdown chunks = %+v", md)
	}
}
