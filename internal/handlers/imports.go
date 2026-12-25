package handlers

import (
	"crypto/sha256"
	"encoding/hex"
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

// maxImageNoteBytes allows full-size phone photos; only a resized JPEG is kept.
const maxImageNoteBytes = 50 << 20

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
	var at *database.Clock
	if v := c.PostForm("occurred_time"); v != "" && date != nil {
		t, err := database.ParseClock(v)
		if err != nil {
			badRequest(c, "occurred_time must be HH:MM")
			return
		}
		at = &t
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
		h.createConversation(c, files[0], selfLabel, date, at)
		return
	}

	type upload struct {
		doc   database.NewDocument
		image []byte // a picture note's JPEG
	}
	var docs []upload
	for _, fh := range files {
		var u upload
		limit := int64(maxDocumentBytes)
		isImage := kind == "personal_note" && imports.IsImageNote(fh.Filename, fh.Header.Get("Content-Type"))
		if isImage {
			limit = maxImageNoteBytes
		}
		data, err := readUpload(fh, limit)
		if err != nil {
			badRequest(c, err.Error())
			return
		}
		content := string(data)
		if isImage {
			if u.image, err = imports.NoteImage(fh.Filename, data); err != nil {
				badRequest(c, err.Error())
				return
			}
			content = "" // the worker adds the picture's description
		} else if err := imports.Prepare(kind, fh.Filename, content, selfLabel); err != nil {
			badRequest(c, err.Error())
			return
		}
		title := documentTitle(fh.Filename, data)
		if isImage {
			title = strings.TrimSuffix(fh.Filename, filepath.Ext(fh.Filename))
		}
		d := database.NewDocument{Kind: kind, Title: title, OccurredOn: date, OccurredTime: at, Filename: fh.Filename, Content: content,
			SelfLabel: selfLabel, ConsentConfirmed: kind == "transcript"}
		if d.OccurredOn == nil {
			if m := dateInName.FindString(fh.Filename); m != "" {
				if day, err := database.ParseDay(m); err == nil {
					d.OccurredOn = &day
				}
			}
		}
		u.doc = d
		docs = append(docs, u)
	}
	out := make([]database.Document, 0, len(docs))
	for _, u := range docs {
		var doc database.Document
		var err error
		if u.image != nil {
			sum := sha256.Sum256(u.image)
			doc, err = h.Store.CreateDocumentWithMedia(c, u.doc, []database.StagedMedia{{Path: database.NoteImagePath, Kind: "image", SHA256: hex.EncodeToString(sum[:]), Data: u.image}})
			if err == nil {
				doc, err = h.Store.Document(c, doc.ID) // with has_image
			}
		} else {
			doc, err = h.Store.CreateDocument(c, u.doc)
		}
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
func (h *Handler) createConversation(c *gin.Context, fh *multipart.FileHeader, selfLabel *string, date *database.Day, at *database.Clock) {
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
		date, at = lastMessageDay(up)
	}
	doc, err := h.Store.CreateDocumentWithMedia(c, database.NewDocument{Kind: "conversation", Title: title, OccurredOn: date, OccurredTime: at, Filename: up.Filename,
		Content: up.Content, SelfLabel: selfLabel, ConsentConfirmed: true}, up.Media)
	if err != nil {
		fail(c, err)
		return
	}
	h.ImportWorker.Wake()
	c.JSON(http.StatusCreated, []database.Document{doc})
}

// lastMessageDay is the day and time of a chat's last dated message (its clock as
// exported), else a date in the file name with no time.
func lastMessageDay(up chatUpload) (*database.Day, *database.Clock) {
	if turns, err := imports.ParseTranscript(up.Filename, up.Content); err == nil {
		for i := len(turns) - 1; i >= 0; i-- {
			if at := turns[i].At; at != nil {
				d := database.NewDay(*at)
				var clock *database.Clock
				if at.Hour() != 0 || at.Minute() != 0 { // exports with dates only parse as midnight
					clock = ptr(database.Clock(at.Format("15:04")))
				}
				return &d, clock
			}
		}
	}
	if m := dateInName.FindString(up.Filename); m != "" {
		if d, err := database.ParseDay(m); err == nil {
			return &d, nil
		}
	}
	return nil, nil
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

// documentImage serves a picture note's JPEG.
func (h *Handler) documentImage(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	img, err := h.Store.NoteImage(c, id)
	if err != nil {
		fail(c, err)
		return
	}
	c.Header("Cache-Control", "private, max-age=86400")
	c.Data(http.StatusOK, "image/jpeg", img)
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
	if err := h.Store.RequeueDocument(c, id); errors.Is(err, database.ErrStillRecording) {
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		return
	} else if err != nil {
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
