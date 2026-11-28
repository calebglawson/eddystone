package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"

	"eddystone/internal/database"
	"eddystone/internal/imports"

	"github.com/gin-gonic/gin"
)

const maxDocumentBytes = 5 << 20

var dateInName = regexp.MustCompile(`(\d{4}-\d{2}-\d{2})`)

func readUpload(fh *multipart.FileHeader, limit int64) ([]byte, error) {
	if fh.Size > limit {
		return nil, fmt.Errorf("%s is larger than %d MB", fh.Filename, limit>>20)
	}
	f, err := fh.Open()
	if err != nil {
		return nil, err
	}
	defer f.Close() //nolint:errcheck
	return io.ReadAll(io.LimitReader(f, limit))
}

// documentTitle prefers a Vibe JSON export's title, else the file name.
func documentTitle(filename string, content []byte) string {
	if strings.EqualFold(filepath.Ext(filename), ".json") {
		var doc struct {
			Title string `json:"title"`
		}
		if json.Unmarshal(content, &doc) == nil && strings.TrimSpace(doc.Title) != "" {
			return strings.TrimSpace(doc.Title)
		}
	}
	return strings.TrimSuffix(filename, filepath.Ext(filename))
}

// createDocuments validates every file before storing any, so a bad file
// doesn't leave half an upload behind.
func (h *Handler) createDocuments(c *gin.Context) {
	form, err := c.MultipartForm()
	if err != nil {
		badRequest(c, "expected a multipart form")
		return
	}
	kind := c.DefaultPostForm("kind", "personal_note")
	var selfLabel *string
	switch kind {
	case "personal_note":
	case "transcript", "conversation":
		if c.PostForm("consent") != "true" {
			badRequest(c, map[string]string{"transcript": errNoConsent, "conversation": errNotParticipant}[kind])
			return
		}
		if v := strings.TrimSpace(c.PostForm("self_label")); v != "" {
			selfLabel = &v
		}
	default:
		badRequest(c, "kind must be personal_note, transcript or conversation")
		return
	}
	var date *database.Day
	if v := c.PostForm("occurred_on"); v != "" {
		d, err := database.ParseDay(v)
		if err != nil {
			badRequest(c, "occurred_on must be YYYY-MM-DD")
			return
		}
		date = &d
	}
	files := form.File["files"]
	if len(files) == 0 {
		badRequest(c, "at least one file is required")
		return
	}
	if kind != "personal_note" && len(files) != 1 {
		badRequest(c, "upload one transcript or conversation at a time")
		return
	}
	if kind == "conversation" {
		h.createConversation(c, files[0], selfLabel, date)
		return
	}

	var docs []database.NewDocument
	for _, fh := range files {
		data, err := readUpload(fh, maxDocumentBytes)
		if err != nil {
			badRequest(c, err.Error())
			return
		}
		if err := imports.Prepare(kind, fh.Filename, string(data), selfLabel); err != nil {
			badRequest(c, err.Error())
			return
		}
		d := database.NewDocument{Kind: kind, Title: documentTitle(fh.Filename, data), OccurredOn: date, Filename: fh.Filename, Content: string(data),
			SelfLabel: selfLabel, ConsentConfirmed: kind == "transcript"}
		if d.OccurredOn == nil {
			if m := dateInName.FindString(fh.Filename); m != "" {
				if day, err := database.ParseDay(m); err == nil {
					d.OccurredOn = &day
				}
			}
		}
		docs = append(docs, d)
	}
	out := make([]database.Document, 0, len(docs))
	for _, d := range docs {
		doc, err := h.Store.CreateDocument(c, d)
		if err != nil {
			fail(c, err)
			return
		}
		out = append(out, doc)
	}
	h.ImportWorker.Wake()
	c.JSON(http.StatusCreated, out)
}

const errNoConsent = "confirm that everyone in the conversation agreed to be recorded and transcribed"

// createConversation stores a chat export (or "Name: text" lines) with its media.
func (h *Handler) createConversation(c *gin.Context, fh *multipart.FileHeader, selfLabel *string, date *database.Day) {
	up, err := readConversation(fh, true)
	if err != nil {
		badRequest(c, err.Error())
		return
	}
	if err := imports.Prepare("conversation", up.Filename, up.Content, selfLabel); err != nil {
		badRequest(c, err.Error())
		return
	}
	title := imports.ChatTitle(up.Content)
	if title == "" {
		title = documentTitle(fh.Filename, []byte(up.Content))
	}
	if date == nil {
		date = lastMessageDay(up)
	}
	doc, err := h.Store.CreateDocumentWithMedia(c, database.NewDocument{Kind: "conversation", Title: title, OccurredOn: date, Filename: up.Filename,
		Content: up.Content, SelfLabel: selfLabel, ConsentConfirmed: true}, up.Media)
	if err != nil {
		fail(c, err)
		return
	}
	h.ImportWorker.Wake()
	c.JSON(http.StatusCreated, []database.Document{doc})
}

// lastMessageDay is the day of a chat's last dated message, else a date in the file name.
func lastMessageDay(up chatUpload) *database.Day {
	if turns, err := imports.ParseTranscript(up.Filename, up.Content); err == nil {
		for i := len(turns) - 1; i >= 0; i-- {
			if turns[i].At != nil {
				if d, err := database.ParseDay(turns[i].At.Format("2006-01-02")); err == nil {
					return &d
				}
			}
		}
	}
	if m := dateInName.FindString(up.Filename); m != "" {
		if d, err := database.ParseDay(m); err == nil {
			return &d
		}
	}
	return nil
}

// transcriptSpeakers reads an uploaded transcript or conversation and lists its speaker
// labels, so the user can say which one is them before uploading it.
func (h *Handler) transcriptSpeakers(c *gin.Context) {
	fh, err := c.FormFile("file")
	if err != nil {
		badRequest(c, "a transcript file is required")
		return
	}
	up, err := readConversation(fh, false)
	if err != nil {
		badRequest(c, err.Error())
		return
	}
	turns, err := imports.ParseTranscript(up.Filename, up.Content)
	if err != nil {
		badRequest(c, fh.Filename+": "+err.Error())
		return
	}
	c.JSON(http.StatusOK, TranscriptSpeakers{Speakers: imports.Speakers(turns)})
}

func (h *Handler) listDocuments(c *gin.Context) {
	docs, err := h.Store.Documents(c)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, docs)
}

func (h *Handler) getDocument(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	d, err := h.Store.Document(c, id)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, d)
}

func (h *Handler) resummarizeDocument(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	if _, err := h.Store.Document(c, id); err != nil {
		fail(c, err)
		return
	}
	if err := h.Store.RequeueDocument(c, id); err != nil {
		fail(c, err)
		return
	}
	h.ImportWorker.Wake()
	c.Status(http.StatusAccepted)
}

func (h *Handler) deleteDocument(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	if err := h.Store.DeleteDocument(c, id); err != nil && !errors.Is(err, database.ErrNotFound) {
		fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}
