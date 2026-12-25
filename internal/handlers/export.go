package handlers

import (
	"archive/zip"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"eddystone/internal/database"

	"github.com/gin-gonic/gin"
)

type exportMessage struct {
	Role      database.MessageRole `json:"role"`
	Text      string               `json:"text"`
	CreatedAt time.Time            `json:"created_at"`
}

type exportSession struct {
	database.Session
	Messages []exportMessage          `json:"messages"`
	Note     *database.Note           `json:"note"`
	Ratings  []database.FeelingRating `json:"feeling_ratings"`
}

type exportDocument struct {
	database.Document
	Content string `json:"content"`
	// Media is what a chat's pictures and voice messages were turned into, by path.
	Media map[string]database.MediaText `json:"media,omitempty"`
	// Segments are an unfinished recording's words, not in Content yet.
	Segments []database.Segment `json:"segments,omitempty"`
	// ImageFile names a picture note's file in the zip.
	ImageFile string `json:"image_file,omitempty"`
	image     []byte
}

type exportResponse struct {
	database.QuestionnaireResponse
	Answers json.RawMessage `json:"answers"`
}

type exportBook struct {
	ID    int64  `json:"id"`
	Title string `json:"title"`
}

// export is everything the user has put into Eddystone or Eddy wrote about them.
// Left out: config and keys, book PDFs (titles only), usage logs, model thinking.
type export struct {
	ExportedAt             time.Time                `json:"exported_at"`
	Profile                database.Profile         `json:"profile"`
	Memory                 database.Memory          `json:"memory"`
	People                 []database.Person        `json:"people"`
	Timeline               []database.TimelineEvent `json:"timeline"`
	Goals                  []database.Goal          `json:"goals"`
	Commitments            []database.Commitment    `json:"commitments"`
	Practices              []database.Practice      `json:"practices"`
	TherapyItems           []database.TherapyItem   `json:"therapy_items"`
	Sessions               []exportSession          `json:"sessions"`
	QuestionnaireResponses []exportResponse         `json:"questionnaire_responses"`
	QuestionnaireChoices   map[string]bool          `json:"questionnaire_choices"`
	Documents              []exportDocument         `json:"documents"`
	Skills                 []database.SkillRow      `json:"skills"`
	Books                  []exportBook             `json:"books"`
	Glossary               []database.GlossaryTerm  `json:"glossary"`
	Settings               database.Settings        `json:"settings"`
}

func (h *Handler) gatherExport(ctx context.Context) (export, error) {
	s := h.Store
	loc := s.Location(ctx) // file names and headings use the user's dates
	e := export{ExportedAt: time.Now().In(loc), QuestionnaireResponses: []exportResponse{}}
	var err error
	if e.Profile, err = s.Profile(ctx); err != nil {
		return e, err
	}
	if e.Memory, err = s.Memory(ctx); err != nil {
		return e, err
	}
	if e.People, err = s.People(ctx); err != nil {
		return e, err
	}
	if e.Timeline, err = s.Timeline(ctx); err != nil {
		return e, err
	}
	if e.Goals, err = s.Goals(ctx, 0); err != nil {
		return e, err
	}
	if e.Commitments, err = s.Commitments(ctx, 0); err != nil {
		return e, err
	}
	if e.Practices, err = s.Practices(ctx); err != nil {
		return e, err
	}
	if e.TherapyItems, err = s.TherapyItems(ctx, true); err != nil {
		return e, err
	}
	responses, err := s.QuestionnaireResponses(ctx)
	if err != nil {
		return e, err
	}
	answers, err := s.QuestionnaireAnswers(ctx)
	if err != nil {
		return e, err
	}
	for _, r := range responses {
		e.QuestionnaireResponses = append(e.QuestionnaireResponses, exportResponse{QuestionnaireResponse: r, Answers: answers[r.ID]})
	}
	if e.Glossary, err = s.GlossaryTerms(ctx); err != nil {
		return e, err
	}
	if e.Settings, err = s.Settings(ctx); err != nil {
		return e, err
	}
	if e.QuestionnaireChoices, err = s.MeasureChoices(ctx); err != nil {
		return e, err
	}
	if e.Skills, err = s.Skills(ctx, ""); err != nil {
		return e, err
	}
	books, err := s.Books(ctx)
	if err != nil {
		return e, err
	}
	for _, b := range books {
		e.Books = append(e.Books, exportBook{ID: b.ID, Title: b.Title})
	}
	sessions, err := s.Sessions(ctx)
	if err != nil {
		return e, err
	}
	for _, item := range sessions {
		sess, err := s.Session(ctx, item.ID)
		if err != nil {
			return e, err
		}
		msgs, err := s.Messages(ctx, item.ID)
		if err != nil {
			return e, err
		}
		note, err := s.Note(ctx, item.ID)
		if err != nil {
			return e, err
		}
		ratings, err := s.FeelingRatings(ctx, item.ID)
		if err != nil {
			return e, err
		}
		sess.StartedAt = sess.StartedAt.In(loc)
		es := exportSession{Session: sess, Note: note, Ratings: ratings, Messages: []exportMessage{}}
		// Text only: stored blocks also hold thinking and tool calls.
		for _, m := range msgs {
			if strings.TrimSpace(m.Text) != "" {
				es.Messages = append(es.Messages, exportMessage{Role: m.Role, Text: m.Text, CreatedAt: m.CreatedAt})
			}
		}
		e.Sessions = append(e.Sessions, es)
	}
	docs, err := s.Documents(ctx)
	if err != nil {
		return e, err
	}
	for _, d := range docs {
		content, err := s.DocumentContent(ctx, d.ID)
		if err != nil {
			return e, err
		}
		ed := exportDocument{Document: d, Content: content}
		if ed.Media, err = s.DocumentMedia(ctx, d.ID); err != nil {
			return e, err
		}
		if d.Status == database.DocumentStatusRecording {
			if ed.Segments, err = s.Segments(ctx, d.ID); err != nil {
				return e, err
			}
		}
		if d.HasImage {
			if ed.image, err = s.NoteImage(ctx, d.ID); err != nil {
				return e, err
			}
			ed.ImageFile = fmt.Sprintf("images/note-%d.jpg", d.ID)
		}
		e.Documents = append(e.Documents, ed)
	}
	return e, nil
}

var unsafeName = regexp.MustCompile(`[^a-z0-9]+`)

func sessionFileName(s exportSession) string {
	slug := strings.Trim(unsafeName.ReplaceAllString(strings.ToLower(s.Title), "-"), "-")
	if len(slug) > 50 {
		slug = strings.Trim(slug[:50], "-")
	}
	if slug == "" {
		slug = "session"
	}
	return fmt.Sprintf("sessions/%s-%d-%s.md", s.StartedAt.Format("2006-01-02"), s.ID, slug)
}

func sessionMarkdown(s exportSession) string {
	var b strings.Builder
	title := s.Title
	if title == "" {
		title = "Session"
	}
	fmt.Fprintf(&b, "# %s\n\n%s\n\n", title, s.StartedAt.Format("Monday 2 January 2006, 15:04"))
	if s.Note != nil {
		fmt.Fprintf(&b, "## Note\n\n%s\n\n", s.Note.SummaryMd)
		if len(s.Note.Themes) > 0 {
			fmt.Fprintf(&b, "Themes: %s\n\n", strings.Join(s.Note.Themes, ", "))
		}
	}
	b.WriteString("## Conversation\n\n")
	for _, m := range s.Messages {
		who := "You"
		if m.Role == "assistant" {
			who = "Eddy"
		}
		fmt.Fprintf(&b, "**%s:** %s\n\n", who, m.Text)
	}
	return b.String()
}

// exportData answers a zip of export.json plus readable Markdown for memory and each session.
func (h *Handler) exportData(c *gin.Context) {
	e, err := h.gatherExport(c)
	if err != nil {
		fail(c, err)
		return
	}
	data, err := json.MarshalIndent(e, "", "  ")
	if err != nil {
		fail(c, err)
		return
	}
	c.Header("Content-Type", "application/zip")
	c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="eddystone-export-%s.zip"`, e.ExportedAt.Format("2006-01-02")))
	c.Status(http.StatusOK)
	z := zip.NewWriter(c.Writer)
	files := []struct{ name, body string }{{"export.json", string(data)}, {"memory.md", e.Memory.BodyMd}}
	for _, s := range e.Sessions {
		files = append(files, struct{ name, body string }{sessionFileName(s), sessionMarkdown(s)})
	}
	for _, d := range e.Documents {
		if d.image != nil {
			files = append(files, struct{ name, body string }{d.ImageFile, string(d.image)})
		}
	}
	for _, f := range files {
		w, err := z.Create(f.name)
		if err != nil {
			_ = c.Error(err)
			return
		}
		if _, err := w.Write([]byte(f.body)); err != nil {
			_ = c.Error(err)
			return
		}
	}
	if err := z.Close(); err != nil {
		_ = c.Error(err)
	}
}
