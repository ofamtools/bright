package audio

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"bright/internal/domain"
)

func detectDictationCapability(platform string, cfg DictationConfig) domain.DictationCapability {
	cap := domain.DictationCapability{
		Platform: platform,
		Model:    cmp.Or(strings.TrimSpace(cfg.Model), "base.en"),
	}

	if path, err := exec.LookPath("ffmpeg"); err == nil && path != "" {
		cap.Recorder, cap.RecorderPath = "ffmpeg", path
	} else if path, err := exec.LookPath("rec"); err == nil && path != "" {
		cap.Recorder, cap.RecorderPath = "rec", path
	} else if path, err := exec.LookPath("sox"); err == nil && path != "" {
		cap.Recorder, cap.RecorderPath = "sox", path
	}

	pref := strings.ToLower(strings.TrimSpace(cfg.Backend))
	if pref == "" {
		pref = "auto"
	}

	tryBackend := func(name string) bool {
		switch name {
		case "whisper-cli":
			path, err := exec.LookPath("whisper-cli")
			if err != nil || path == "" {
				return false
			}
			modelPath := resolveWhisperCPPModel(cfg.Model)
			if modelPath == "" {
				return false
			}
			cap.STTBackend, cap.STTPath, cap.Model = "whisper-cli", path, modelPath
			return true
		case "mlx_whisper":
			path, err := exec.LookPath("mlx_whisper")
			if err != nil || path == "" {
				return false
			}
			cap.STTBackend, cap.STTPath = "mlx_whisper", path
			return true
		case "whisper":
			path, err := exec.LookPath("whisper")
			if err != nil || path == "" {
				return false
			}
			cap.STTBackend, cap.STTPath = "whisper", path
			return true
		case "elevenlabs":
			if strings.TrimSpace(os.Getenv("ELEVENLABS_API_KEY")) == "" {
				return false
			}
			cap.STTBackend, cap.STTPath, cap.Model = "elevenlabs", "https://api.elevenlabs.io/v1/speech-to-text", "scribe_v2"
			return true
		case "openai":
			if strings.TrimSpace(os.Getenv("OPENAI_API_KEY")) == "" {
				return false
			}
			cap.STTBackend, cap.STTPath, cap.Model = "openai", "https://api.openai.com/v1/audio/transcriptions", "whisper-1"
			return true
		}
		return false
	}

	if pref != "auto" {
		_ = tryBackend(pref)
	} else {
		for _, candidate := range []string{"mlx_whisper", "whisper-cli", "whisper", "elevenlabs", "openai"} {
			if tryBackend(candidate) {
				break
			}
		}
	}

	cap.Available = cap.Recorder != "" && cap.STTBackend != ""
	if !cap.Available {
		var missing []string
		if cap.Recorder == "" {
			missing = append(missing, "recorder (install `brew install ffmpeg` or `sox`)")
		}
		if cap.STTBackend == "" {
			missing = append(missing, "STT backend (install `whisper` / `mlx_whisper` / `whisper-cli` + ggml model, or set ELEVENLABS_API_KEY / OPENAI_API_KEY)")
		}
		cap.SetupHint = "Missing " + strings.Join(missing, " and ") + ". You can still type or paste text in the dictation modal."
	}
	return cap
}

func resolveWhisperCPPModel(configured string) string {
	configured = strings.TrimSpace(configured)
	if configured != "" {
		if info, err := os.Stat(configured); err == nil && !info.IsDir() {
			return configured
		}
	}
	home, _ := os.UserHomeDir()
	searchDirs := []string{
		filepath.Join(home, ".cache", "whisper"),
		filepath.Join(home, ".local", "share", "whisper"),
		filepath.Join(home, "models"),
		"/opt/homebrew/share/whisper.cpp",
		"/usr/local/share/whisper.cpp",
	}
	preferred := []string{"ggml-base.en.bin", "ggml-base.bin", "ggml-small.en.bin", "ggml-tiny.en.bin", "ggml-tiny.bin"}
	if configured != "" && strings.HasSuffix(configured, ".bin") {
		preferred = append([]string{filepath.Base(configured)}, preferred...)
	}
	for _, dir := range searchDirs {
		for _, name := range preferred {
			p := filepath.Join(dir, name)
			if info, err := os.Stat(p); err == nil && !info.IsDir() && info.Size() > 1024*1024 {
				return p
			}
		}
	}
	return ""
}

func transcribeAudio(ctx context.Context, cfg DictationConfig, wavPath string) (string, string, error) {
	if _, err := os.Stat(wavPath); err != nil {
		return "", "", fmt.Errorf("audio file not found: %w", err)
	}
	cap := detectDictationCapability(platformName(), cfg)
	if cap.STTBackend == "" {
		return "", "", errors.New(cmp.Or(cap.SetupHint, "no STT backend configured"))
	}

	switch cap.STTBackend {
	case "whisper-cli":
		text, err := transcribeWhisperCLI(ctx, cap.STTPath, cap.Model, cfg, wavPath)
		return text, "whisper-cli", err
	case "whisper":
		text, err := transcribeWhisperPython(ctx, cap.STTPath, cfg, wavPath)
		return text, "whisper", err
	case "mlx_whisper":
		text, err := transcribeMLXWhisper(ctx, cap.STTPath, cfg, wavPath)
		return text, "mlx_whisper", err
	case "elevenlabs":
		text, err := transcribeElevenLabs(ctx, wavPath, cfg.Language)
		return text, "elevenlabs", err
	case "openai":
		text, err := transcribeOpenAI(ctx, wavPath, cfg.Language, cfg.Prompt)
		return text, "openai", err
	default:
		return "", cap.STTBackend, fmt.Errorf("unsupported STT backend %q", cap.STTBackend)
	}
}

func transcribeWhisperCLI(ctx context.Context, bin, modelPath string, cfg DictationConfig, wavPath string) (string, error) {
	args := []string{"-m", modelPath, "-f", wavPath, "-nt", "--no-prints"}
	if lang := strings.TrimSpace(cfg.Language); lang != "" {
		args = append(args, "-l", lang)
	}
	if prompt := strings.TrimSpace(cfg.Prompt); prompt != "" {
		args = append(args, "--prompt", prompt)
	}
	out, err := runCommand(ctx, bin, args...)
	if err != nil {
		return "", fmt.Errorf("whisper-cli: %s (%w)", strings.TrimSpace(string(out)), err)
	}
	return cleanTranscript(string(out)), nil
}

func transcribeWhisperPython(ctx context.Context, bin string, cfg DictationConfig, wavPath string) (string, error) {
	tmpDir, err := os.MkdirTemp("", "bright-whisper-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmpDir)

	model := cmp.Or(strings.TrimSpace(cfg.Model), "base.en")
	args := []string{
		wavPath,
		"--model", model,
		"--output_format", "txt",
		"--output_dir", tmpDir,
		"--fp16", "False",
		"--verbose", "False",
	}
	if lang := strings.TrimSpace(cfg.Language); lang != "" {
		args = append(args, "--language", lang)
	}
	if prompt := strings.TrimSpace(cfg.Prompt); prompt != "" {
		args = append(args, "--initial_prompt", prompt)
	}
	out, err := runCommand(ctx, bin, args...)
	if err != nil {
		return "", fmt.Errorf("whisper: %s (%w)", strings.TrimSpace(string(out)), err)
	}
	base := strings.TrimSuffix(filepath.Base(wavPath), filepath.Ext(wavPath))
	txtPath := filepath.Join(tmpDir, base+".txt")
	raw, err := os.ReadFile(txtPath)
	if err != nil {
		return cleanTranscript(string(out)), nil
	}
	return cleanTranscript(string(raw)), nil
}

func transcribeMLXWhisper(ctx context.Context, bin string, cfg DictationConfig, wavPath string) (string, error) {
	tmpDir, err := os.MkdirTemp("", "bright-mlx-whisper-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmpDir)

	args := []string{wavPath, "--output-format", "txt", "--output-dir", tmpDir}
	if model := strings.TrimSpace(cfg.Model); model != "" {
		args = append(args, "--model", model)
	}
	if lang := strings.TrimSpace(cfg.Language); lang != "" {
		args = append(args, "--language", lang)
	}
	if prompt := strings.TrimSpace(cfg.Prompt); prompt != "" {
		args = append(args, "--initial-prompt", prompt)
	}
	out, err := runCommand(ctx, bin, args...)
	if err != nil {
		return "", fmt.Errorf("mlx_whisper: %s (%w)", strings.TrimSpace(string(out)), err)
	}
	base := strings.TrimSuffix(filepath.Base(wavPath), filepath.Ext(wavPath))
	if raw, err := os.ReadFile(filepath.Join(tmpDir, base+".txt")); err == nil {
		return cleanTranscript(string(raw)), nil
	}
	return cleanTranscript(string(out)), nil
}

func transcribeElevenLabs(ctx context.Context, wavPath, language string) (string, error) {
	apiKey := strings.TrimSpace(os.Getenv("ELEVENLABS_API_KEY"))
	if apiKey == "" {
		return "", errors.New("ELEVENLABS_API_KEY is not set")
	}
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	_ = mw.WriteField("model_id", "scribe_v2")
	if lang := strings.TrimSpace(language); lang != "" {
		_ = mw.WriteField("language_code", lang)
	}
	if err := attachMultipartFile(mw, "file", wavPath); err != nil {
		return "", err
	}
	_ = mw.Close()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.elevenlabs.io/v1/speech-to-text", &body)
	if err != nil {
		return "", err
	}
	req.Header.Set("xi-api-key", apiKey)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	client := &http.Client{Timeout: 60 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		return "", fmt.Errorf("elevenlabs STT HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var parsed struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", err
	}
	return cleanTranscript(parsed.Text), nil
}

func transcribeOpenAI(ctx context.Context, wavPath, language, prompt string) (string, error) {
	apiKey := strings.TrimSpace(os.Getenv("OPENAI_API_KEY"))
	if apiKey == "" {
		return "", errors.New("OPENAI_API_KEY is not set")
	}
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	_ = mw.WriteField("model", "whisper-1")
	if lang := strings.TrimSpace(language); lang != "" {
		_ = mw.WriteField("language", lang)
	}
	if strings.TrimSpace(prompt) != "" {
		_ = mw.WriteField("prompt", strings.TrimSpace(prompt))
	}
	if err := attachMultipartFile(mw, "file", wavPath); err != nil {
		return "", err
	}
	_ = mw.Close()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.openai.com/v1/audio/transcriptions", &body)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	client := &http.Client{Timeout: 60 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		return "", fmt.Errorf("openai STT HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var parsed struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", err
	}
	return cleanTranscript(parsed.Text), nil
}

func attachMultipartFile(mw *multipart.Writer, field, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	part, err := mw.CreateFormFile(field, filepath.Base(path))
	if err != nil {
		return err
	}
	_, err = io.Copy(part, f)
	return err
}

func cleanTranscript(raw string) string {
	var lines []string
	for _, line := range strings.Split(strings.TrimSpace(raw), "\n") {
		s := strings.TrimSpace(line)
		if s == "" || strings.HasPrefix(s, "[BLANK_AUDIO]") {
			continue
		}
		lines = append(lines, s)
	}
	return strings.TrimSpace(strings.Join(lines, " "))
}
