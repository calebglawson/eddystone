package imports

import (
	"strings"

	"eddystone/internal/database"
)

const (
	chunkWords   = 300
	maxTurnWords = 600
)

// ChunkTurns groups whole turns into ~300-word chunks; only turns over 600
// words are split.
func ChunkTurns(turns []Turn) []database.Chunk {
	var pieces []Turn
	for _, t := range turns {
		words := strings.Fields(t.Text)
		if len(words) <= maxTurnWords {
			pieces = append(pieces, t)
			continue
		}
		for i := 0; i < len(words); i += chunkWords {
			p := t
			p.Text = strings.Join(words[i:min(i+chunkWords, len(words))], " ")
			if i > 0 {
				p.Start = nil
			}
			pieces = append(pieces, p)
		}
	}

	var out []database.Chunk
	var cur []Turn
	n := 0
	flush := func() {
		if len(cur) == 0 {
			return
		}
		var b strings.Builder
		speaker := cur[0].Speaker
		for i, t := range cur {
			if i > 0 {
				b.WriteString("\n")
			}
			b.WriteString(t.Speaker)
			b.WriteString(": ")
			b.WriteString(t.Text)
			if t.Speaker != speaker {
				speaker = ""
			}
		}
		c := database.Chunk{Text: b.String(), StartSeconds: cur[0].Start}
		if speaker != "" {
			c.Speaker = &speaker
		}
		out = append(out, c)
		cur, n = nil, 0
	}
	for _, p := range pieces {
		w := len(strings.Fields(p.Text))
		if n > 0 && n+w > chunkWords {
			flush()
		}
		cur = append(cur, p)
		n += w
	}
	flush()
	return out
}

// ChunkMarkdown splits a note at blank lines into ~300-word chunks, keeping
// each heading with the paragraph that follows it.
func ChunkMarkdown(md string) []database.Chunk {
	var out []database.Chunk
	var cur []string
	n := 0
	heading := ""
	flush := func() {
		if len(cur) > 0 {
			out = append(out, database.Chunk{Text: strings.Join(cur, "\n\n")})
		}
		cur, n = nil, 0
	}
	for _, block := range strings.Split(strings.ReplaceAll(md, "\r\n", "\n"), "\n\n") {
		block = strings.TrimSpace(block)
		if block == "" {
			continue
		}
		if strings.HasPrefix(block, "#") && !strings.Contains(block, "\n") {
			heading = strings.TrimSpace(heading + "\n" + block)
			continue
		}
		if heading != "" {
			block = heading + "\n" + block
			heading = ""
		}
		w := len(strings.Fields(block))
		if n > 0 && n+w > chunkWords {
			flush()
		}
		cur = append(cur, block)
		n += w
	}
	if heading != "" {
		cur = append(cur, heading)
	}
	flush()
	return out
}
