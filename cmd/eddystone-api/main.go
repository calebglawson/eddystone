package main

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"time"
	_ "time/tzdata" // time zone names load even where the system has no zoneinfo (containers)

	"eddystone/internal/assistant"
	"eddystone/internal/authoring"
	"eddystone/internal/config"
	"eddystone/internal/database"
	"eddystone/internal/embed"
	"eddystone/internal/handlers"
	"eddystone/internal/imports"
	"eddystone/internal/instruments"
	"eddystone/internal/library"
	"eddystone/internal/reminders"
	"eddystone/internal/speech"
	"eddystone/internal/transcribe"
	"eddystone/internal/worker"

	"github.com/gin-gonic/gin"
	"golang.org/x/term"

	_ "github.com/lib/pq"
)

func main() {
	configPath := flag.String("config", config.DefaultPath, "path to Eddystone config file")
	migrateOnly := flag.Bool("migrate-only", false, "apply migrations and exit")
	backfillMemory := flag.Bool("backfill-memory", false, "rebuild the client memory from all session notes and exit")
	tidyTags := flag.Bool("tidy-tags", false, "ask Claude to consolidate skill frameworks and tags; print the rename map as JSON and a preview, change nothing, and exit")
	tidyTagsApply := flag.String("tidy-tags-apply", "", "apply a rename map file from -tidy-tags to skill rows and library files, and exit")
	tidyThemes := flag.Bool("tidy-themes", false, "ask Claude which session themes are near-duplicates; print the alias map as JSON, change nothing, and exit")
	tidyThemesApply := flag.String("tidy-themes-apply", "", "save an alias map file from -tidy-themes so Insights counts those themes as one (notes are not changed), and exit")
	remindNow := flag.Bool("remind-now", false, "send the daily reminder now if anything is due, and exit")
	resetLogin := flag.Bool("reset-login", false, "ask for a new username and password in the terminal, replace the login with them, sign out every browser, and exit")
	flag.Parse()

	cfg, err := config.Load(*configPath)
	if err != nil {
		fatal("failed to load config", err)
	}
	db, err := sql.Open("postgres", cfg.DatabaseURL)
	if err != nil {
		fatal("failed to open database", err)
	}
	defer db.Close() //nolint:errcheck
	if err := database.Migrate(context.Background(), db); err != nil {
		fatal("failed to migrate database", err)
	}
	if *migrateOnly {
		return
	}
	if *resetLogin {
		if err := resetLoginCLI(database.NewStore(db)); err != nil {
			fatal("reset login failed", err)
		}
		slog.Info("login replaced; every browser is signed out")
		return
	}

	ctx := context.Background()
	store := database.NewStore(db)
	if cfg.EmbedURL != "" {
		store.Embedder = embed.New(cfg.EmbedURL)
	}
	// The library starts empty: books you add fill it, and library_dir may point at your own files.
	seed, err := library.Load(cfg.LibraryDir)
	if errors.Is(err, library.ErrNoSkills) {
		seed, err = nil, nil
	}
	if err != nil {
		fatal("failed to load skill library", err)
	}
	for _, dir := range cfg.ExtraLibraryDirs {
		extra, err := library.Load(dir)
		if err != nil {
			fatal("failed to load extra skill library", err)
		}
		seed = append(seed, extra...)
	}
	lib, err := library.NewStore(ctx, seed, store.LibrarySource)
	if err != nil {
		fatal("failed to load authored skills", err)
	}
	slog.Info("loaded skill library", "skills", len(lib.Get().All()))

	reg, err := instruments.Load(cfg.ExtraInstrumentsDir)
	if err != nil {
		fatal("failed to load instruments", err)
	}
	if n, err := store.RescoreStale(ctx, func(code string, answers map[int]int) (any, error) {
		d, ok := reg.Get(code)
		if !ok {
			return nil, nil // its definition was removed; leave the stored answers as they are
		}
		return d.Score(answers)
	}); err != nil {
		fatal("failed to rescore stored responses", err)
	} else if n > 0 {
		slog.Info("rescored stored responses", "count", n)
	}

	calls := map[string]assistant.CallSettings{}
	for kind, call := range cfg.Calls {
		calls[kind] = assistant.CallSettings{Model: call.Model, Effort: call.Effort}
	}
	claude := assistant.NewClaude(cfg.AnthropicAPIKey, cfg.Model, calls)
	claude.ShortCache = cfg.ShortCache
	windowCtx, cancelWindow := context.WithTimeout(ctx, 5*time.Second)
	claude.LoadWindow(windowCtx)
	cancelWindow()
	if cfg.DebugUsage {
		claude.Debug = assistant.NewUsageLog(200)
		slog.Info("debug_usage on: recent model calls are kept in memory at /api/debug/usage")
	}
	sessions := assistant.NewService(store, lib, reg, claude)
	sessions.Window = claude.Window()
	sessions.TimeLimits = assistant.TimeLimits{WeekHours: cfg.TimeLimits.WeekHours, DayHours: cfg.TimeLimits.DayHours, WeekSessions: cfg.TimeLimits.WeekSessions}
	sessions.Crisis = cfg.CrisisResources
	if *backfillMemory {
		if err := sessions.BackfillMemory(ctx); err != nil {
			fatal("memory backfill failed", err)
		}
		slog.Info("memory rebuilt from session notes")
		return
	}
	if *tidyTags || *tidyTagsApply != "" {
		if err := tidyTagsCLI(ctx, store, claude, cfg.LibraryDir, *tidyTagsApply); err != nil {
			fatal("tidy tags failed", err)
		}
		return
	}
	if *tidyThemes || *tidyThemesApply != "" {
		if err := tidyThemesCLI(ctx, store, claude, *tidyThemesApply); err != nil {
			fatal("tidy themes failed", err)
		}
		return
	}
	media := &imports.MediaProcessor{Store: store, Model: claude, FFmpeg: imports.FindFFmpeg()}
	if cfg.WhisperURL != "" {
		media.Whisper = transcribe.NewWhisperTimeout(cfg.WhisperURL, 10*time.Minute)
	}
	if media.FFmpeg == "" || media.Whisper == nil {
		slog.Warn("voice messages in conversations won't be transcribed", "ffmpeg", media.FFmpeg != "", "whisper", media.Whisper != nil)
	}
	importer := &imports.Processor{Store: store, Model: claude, Media: media}
	sessions.Debriefs = importer
	drafter := &authoring.Drafter{Store: store, Model: claude, Library: lib, BookDir: filepath.Join(cfg.DataDir, "books")}
	importWorker := worker.New("imports", store.PendingDocumentIDs, importer.Process)
	draftWorker := worker.New("skill-drafts", store.PendingDraftJobIDs, drafter.Process)
	go func() {
		if err := sessions.FinishMemory(ctx); err != nil {
			slog.Error("pending memory update failed", "error", err)
		}
	}()
	go importWorker.Run(ctx)
	go draftWorker.Run(ctx)
	if store.Embedder != nil {
		go indexEmbeddings(ctx, store)
	}

	booksEnabled := authoring.Available()
	if booksEnabled {
		sessions.Sources = drafter.SourcePages
	}
	if !booksEnabled {
		slog.Warn("book uploads disabled", "hint", authoring.InstallHint)
	}
	if ocr := (authoring.OCR{Lang: cfg.OCRLanguage}); ocr.Available() {
		drafter.OCR = &ocr
	} else if booksEnabled {
		slog.Warn("scanned books can't be read", "lang", cfg.OCRLanguage, "hint", authoring.OCRHint)
	}
	voice := handlers.Voice{DefaultVoice: cfg.TTSVoice}
	if cfg.WhisperURL != "" {
		voice.Whisper = transcribe.NewWhisper(cfg.WhisperURL)
		if addr, err := handlers.HostPort(cfg.WhisperURL); err == nil {
			voice.WarmAddrs = append(voice.WarmAddrs, addr)
		}
	}
	if cfg.TTSURL != "" {
		voice.Kokoro = speech.NewKokoro(cfg.TTSURL)
		sessions.Voices = voice.Kokoro.Voices
		if addr, err := handlers.HostPort(cfg.TTSURL); err == nil {
			voice.WarmAddrs = append(voice.WarmAddrs, addr)
		}
	}
	h := &handlers.Handler{
		Store:        store,
		Library:      lib,
		Assistant:    sessions,
		ImportWorker: importWorker,
		DraftWorker:  draftWorker,
		Drafter:      drafter,
		BooksEnabled: booksEnabled,
		Instruments:  reg,
		Voice:        voice,
		UsageLog:     claude.Debug,
		Crisis:       cfg.CrisisResources,
	}

	if cfg.NtfyURL != "" && cfg.NtfyTopic != "" {
		daily := &reminders.Daily{
			Store: store, Instruments: reg, AppURL: cfg.AppURL, At: cfg.ReminderTime,
			Ntfy: reminders.Ntfy{URL: cfg.NtfyURL, Topic: cfg.NtfyTopic, Token: cfg.NtfyToken},
		}
		if *remindNow {
			sent, err := daily.SendNow(context.Background())
			if err != nil {
				fatal("reminder failed", err)
			}
			slog.Info("reminder", "sent", sent)
			return
		}
		go daily.Run(context.Background())
		h.Reminders, h.ReminderDefault = true, daily.At
		slog.Info("reminders on", "default_morning", daily.At)
	} else if *remindNow {
		fatal("reminder failed", errors.New("set ntfy_url and ntfy_topic in the config"))
	}

	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.Use(gin.Recovery())
	// Only Caddy on loopback may say who the client is (X-Forwarded-For), for the sign-in lockout.
	if err := r.SetTrustedProxies([]string{"127.0.0.1", "::1"}); err != nil {
		fatal("failed to set trusted proxies", err)
	}
	auth := handlers.NewAuth(store, cfg.APIToken, cfg.CrisisResources)
	auth.RegisterPublic(r.Group("/api"))
	api := r.Group("/api", auth.Require())
	auth.RegisterSignedIn(api)
	h.Register(api)

	// Loopback by default: Caddy terminates TLS; the browser signs in to Eddystone itself.
	addr := net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port))
	slog.Info("listening", "addr", addr)
	if err := r.Run(addr); err != nil {
		fatal("server stopped", err)
	}
}

// resetLoginCLI asks for the new login in the terminal, so the app is never left without one.
func resetLoginCLI(store *database.Store) error {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		return errors.New("run it in a terminal: it asks for the new password")
	}
	fmt.Fprint(os.Stderr, "New username: ")
	username, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil {
		return err
	}
	fmt.Fprint(os.Stderr, "New password (at least 12 characters): ")
	password, err := term.ReadPassword(fd)
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return err
	}
	fmt.Fprint(os.Stderr, "Same password again: ")
	again, err := term.ReadPassword(fd)
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return err
	}
	if string(password) != string(again) {
		return errors.New("the passwords don't match")
	}
	return handlers.SetLogin(context.Background(), store, username, string(password))
}

func fatal(msg string, err error) {
	slog.Error(msg, "error", err)
	os.Exit(1)
}

// tidyTagsCLI proposes a rename map (mapPath empty) or applies one. The two steps are
// separate so the map can be reviewed and applied the same way to every copy of the library.
func tidyTagsCLI(ctx context.Context, store *database.Store, model imports.Structurer, libDir, mapPath string) error {
	targets, err := authoring.TidyTargets(ctx, store, libDir)
	if err != nil {
		return err
	}
	var m authoring.TagMap
	if mapPath == "" {
		skills := make([]library.Skill, len(targets))
		for i, t := range targets {
			skills[i] = t.Skill
		}
		if m, err = authoring.ProposeTagMap(ctx, model, skills); err != nil {
			return err
		}
		out, _ := json.MarshalIndent(m, "", "  ")
		fmt.Println(string(out))
	} else {
		data, err := os.ReadFile(mapPath)
		if err != nil {
			return err
		}
		if err := json.Unmarshal(data, &m); err != nil {
			return fmt.Errorf("%s: %w", mapPath, err)
		}
	}
	changes, err := authoring.TidyTags(ctx, store, targets, m, mapPath != "", os.Stderr)
	for _, ch := range changes {
		fmt.Fprintln(os.Stderr, ch)
	}
	verb := map[bool]string{true: "changed", false: "would change"}[mapPath != ""]
	fmt.Fprintf(os.Stderr, "%s %d skills\n", verb, len(changes))
	return err
}

// tidyThemesCLI proposes theme aliases (mapPath empty) or saves a reviewed map.
func tidyThemesCLI(ctx context.Context, store *database.Store, model imports.Structurer, mapPath string) error {
	if mapPath != "" {
		data, err := os.ReadFile(mapPath)
		if err != nil {
			return err
		}
		var m map[string]string
		if err := json.Unmarshal(data, &m); err != nil {
			return fmt.Errorf("%s: %w", mapPath, err)
		}
		if err := store.SetThemeAliases(ctx, m); err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "saved %d theme aliases\n", len(m))
		return nil
	}
	themes, err := store.ThemeCounts(ctx, 500)
	if err != nil {
		return err
	}
	m, err := authoring.ProposeThemeAliases(ctx, model, themes)
	if err != nil {
		return err
	}
	out, _ := json.MarshalIndent(m, "", "  ")
	fmt.Println(string(out))
	for from, to := range m {
		fmt.Fprintf(os.Stderr, "%q -> %q\n", from, to)
	}
	fmt.Fprintf(os.Stderr, "would merge %d themes; save the JSON to a file and pass it to -tidy-themes-apply\n", len(m))
	return nil
}

// indexEmbeddings embeds new and changed passages every minute; the first pass covers all
// existing history. An unreachable server is logged once until it is back.
func indexEmbeddings(ctx context.Context, store *database.Store) {
	down := false
	for {
		n, err := store.IndexEmbeddings(ctx)
		if err != nil && !down {
			slog.Warn("indexing for search by meaning failed; retrying every minute", "error", err)
		}
		down = err != nil
		if n > 0 {
			slog.Info("indexed for search by meaning", "passages", n)
		}
		time.Sleep(time.Minute)
	}
}
