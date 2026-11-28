package config

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

const DefaultPath = ".eddy_config.json"

const DefaultCrisisResources = "In the US, call or text 988 (Suicide & Crisis Lifeline) any time. If you are in immediate danger, call 911 or go to the nearest emergency room."

type Config struct {
	DatabaseURL string `json:"database_url"`
	Port        int    `json:"port"`
	// Host is the address the API listens on; 127.0.0.1 unless set (containers use 0.0.0.0).
	Host     string `json:"host"`
	APIToken string `json:"api_token"`
	// AnthropicAPIKey may be empty; the SDK then falls back to ANTHROPIC_API_KEY
	// or an `ant auth login` profile.
	AnthropicAPIKey string `json:"anthropic_api_key"`
	Model           string `json:"model"`
	// Calls overrides model and/or effort per kind of call (chat, note, memory,
	// import_digest, ...); unset kinds use Model and eddy's per-kind effort.
	Calls      map[string]Call `json:"calls"`
	LibraryDir string          `json:"library_dir"`
	// ExtraLibraryDirs and ExtraInstrumentsDir load your own skill files and
	// questionnaire definitions from outside the repo, next to the bundled ones.
	ExtraLibraryDirs    []string `json:"extra_library_dirs"`
	ExtraInstrumentsDir string   `json:"extra_instruments_dir"`
	// CrisisResources replaces the default US crisis lines in the safety prompt
	// and the app's crisis notices, e.g. "In the UK, call 111 or Samaritans on 116 123; in an emergency call 999."
	CrisisResources string `json:"crisis_resources"`
	// DataDir holds uploaded book PDFs.
	DataDir string `json:"data_dir"`
	// WhisperURL and TTSURL point at the local speech services; empty turns the feature off.
	WhisperURL string `json:"whisper_url"`
	TTSURL     string `json:"tts_url"`
	TTSVoice   string `json:"tts_voice"`
	// SafetyPrompt adds crisis guidance to the system prompt. On unless the
	// environment sets EDDY_SAFETY_PROMPT=off.
	SafetyPrompt bool `json:"-"`
	// DebugUsage keeps the last model calls in memory with what filled their
	// context, served at /api/debug/usage. Off by default.
	DebugUsage bool `json:"debug_usage"`
	// Ntfy* turn on a daily notification at ReminderTime ("HH:MM", local) when check-ins or
	// commitments are due; off while NtfyURL or NtfyTopic is empty. AppURL is the link it opens.
	NtfyURL      string `json:"ntfy_url"`
	NtfyTopic    string `json:"ntfy_topic"`
	NtfyToken    string `json:"ntfy_token"`
	ReminderTime string `json:"reminder_time"`
	AppURL       string `json:"app_url"`
}

type Call struct {
	Model  string `json:"model"`
	Effort string `json:"effort"` // low | medium | high | xhigh | max
}

func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("failed to read config file %s: %w", path, err)
	}
	var c Config
	if err := json.Unmarshal(data, &c); err != nil {
		return nil, fmt.Errorf("failed to parse config file %s: %w", path, err)
	}
	// The environment wins over the file, so containers can share one config file.
	if v := os.Getenv("EDDY_DATABASE_URL"); v != "" {
		c.DatabaseURL = v
	}
	if v := os.Getenv("EDDY_API_TOKEN"); v != "" {
		c.APIToken = v
	}
	if c.DatabaseURL == "" {
		return nil, fmt.Errorf("database_url is required in config file %s", path)
	}
	// Not defaulted: an empty or guessable token would leave the API unauthenticated.
	if c.APIToken == "" {
		return nil, fmt.Errorf("api_token is required in config file %s", path)
	}
	if c.Port == 0 {
		c.Port = 8090
	}
	if c.Host == "" {
		c.Host = "127.0.0.1"
	}
	if c.Model == "" {
		c.Model = "claude-opus-5-5"
	}
	for kind, call := range c.Calls {
		switch call.Effort {
		case "", "low", "medium", "high", "xhigh", "max":
		default:
			return nil, fmt.Errorf("calls.%s.effort %q in config file %s: use low, medium, high, xhigh or max", kind, call.Effort, path)
		}
	}
	if c.LibraryDir == "" {
		c.LibraryDir = "library/skills"
	}
	if c.TTSVoice == "" {
		c.TTSVoice = "am_michael"
	}
	if c.ReminderTime == "" {
		c.ReminderTime = "09:00"
	}
	if c.CrisisResources == "" {
		c.CrisisResources = DefaultCrisisResources
	}
	if c.DataDir == "" {
		c.DataDir = "data"
	}
	c.SafetyPrompt = !strings.EqualFold(strings.TrimSpace(os.Getenv("EDDY_SAFETY_PROMPT")), "off")
	return &c, nil
}
