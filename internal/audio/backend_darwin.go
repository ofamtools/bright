//go:build darwin

package audio

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"bright/internal/domain"
)

type darwinBackend struct {
	mu            sync.Mutex
	savedInputVol int
}

func newDarwinBackend() *darwinBackend {
	return &darwinBackend{savedInputVol: 50}
}

func newPlatformBackend() Backend {
	return newDarwinBackend()
}

func (b *darwinBackend) Snapshot(ctx context.Context, cfg DictationConfig) (domain.AudioView, error) {
	view := domain.AudioView{
		Platform: "darwin",
		At:       time.Now(),
	}

	vol, volErr := b.readVolume(ctx)
	if volErr != nil {
		view.Problems = append(view.Problems, "volume: "+volErr.Error())
	} else {
		view.Volume = vol
	}

	outs, ins, devErr := b.listDevices(ctx)
	if devErr != nil {
		view.Problems = append(view.Problems, "devices: "+devErr.Error())
	} else {
		view.Outputs = outs
		view.Inputs = ins
	}

	media, medErr := b.listMedia(ctx)
	if medErr != nil {
		view.Problems = append(view.Problems, "media: "+medErr.Error())
	} else {
		view.Media = media
	}

	view.Dictation = b.DetectDictation(cfg)
	return view, nil
}

var (
	reOutVol   = regexp.MustCompile(`output volume:(\d+)`)
	reInVol    = regexp.MustCompile(`input volume:(\d+)`)
	reAlertVol = regexp.MustCompile(`alert volume:(\d+)`)
	reOutMuted = regexp.MustCompile(`output muted:(true|false)`)
)

func (b *darwinBackend) readVolume(ctx context.Context) (domain.AudioVolume, error) {
	out, err := runCommand(ctx, "osascript", "-e", "get volume settings")
	if err != nil {
		return domain.AudioVolume{}, fmt.Errorf("osascript get volume settings: %w", err)
	}
	raw := strings.TrimSpace(string(out))
	vol := domain.AudioVolume{Known: true}
	if m := reOutVol.FindStringSubmatch(raw); len(m) == 2 {
		vol.OutputVolume, _ = strconv.Atoi(m[1])
	}
	if m := reInVol.FindStringSubmatch(raw); len(m) == 2 {
		vol.InputVolume, _ = strconv.Atoi(m[1])
		vol.InputMuted = vol.InputVolume == 0
		if vol.InputVolume > 0 {
			b.mu.Lock()
			b.savedInputVol = vol.InputVolume
			b.mu.Unlock()
		}
	}
	if m := reAlertVol.FindStringSubmatch(raw); len(m) == 2 {
		vol.AlertVolume, _ = strconv.Atoi(m[1])
	}
	if m := reOutMuted.FindStringSubmatch(raw); len(m) == 2 {
		vol.OutputMuted = m[1] == "true"
	}
	return vol, nil
}

func (b *darwinBackend) SetVolume(ctx context.Context, kind string, level int) (domain.AudioVolume, error) {
	level = max(0, min(100, level))
	var script string
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case domain.AudioDeviceInput:
		script = fmt.Sprintf("set volume input volume %d", level)
		if level > 0 {
			b.mu.Lock()
			b.savedInputVol = level
			b.mu.Unlock()
		}
	default:
		script = fmt.Sprintf("set volume output volume %d", level)
	}
	if out, err := runCommand(ctx, "osascript", "-e", script); err != nil {
		return domain.AudioVolume{}, fmt.Errorf("set %s volume: %s (%w)", kind, strings.TrimSpace(string(out)), err)
	}
	return b.readVolume(ctx)
}

func (b *darwinBackend) SetMute(ctx context.Context, kind string, muted bool) (domain.AudioVolume, error) {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case domain.AudioDeviceInput:
		if muted {
			if cur, err := b.readVolume(ctx); err == nil && cur.InputVolume > 0 {
				b.mu.Lock()
				b.savedInputVol = cur.InputVolume
				b.mu.Unlock()
			}
			return b.SetVolume(ctx, domain.AudioDeviceInput, 0)
		}
		b.mu.Lock()
		restore := b.savedInputVol
		b.mu.Unlock()
		if restore <= 0 {
			restore = 50
		}
		return b.SetVolume(ctx, domain.AudioDeviceInput, restore)
	default:
		flag := "false"
		if muted {
			flag = "true"
		}
		if out, err := runCommand(ctx, "osascript", "-e", "set volume output muted "+flag); err != nil {
			return domain.AudioVolume{}, fmt.Errorf("set output mute: %s (%w)", strings.TrimSpace(string(out)), err)
		}
		return b.readVolume(ctx)
	}
}

func (b *darwinBackend) ToggleMute(ctx context.Context, kind string) (domain.AudioVolume, error) {
	cur, err := b.readVolume(ctx)
	if err != nil {
		return domain.AudioVolume{}, err
	}
	if strings.ToLower(strings.TrimSpace(kind)) == domain.AudioDeviceInput {
		return b.SetMute(ctx, domain.AudioDeviceInput, !cur.InputMuted)
	}
	return b.SetMute(ctx, domain.AudioDeviceOutput, !cur.OutputMuted)
}

type spAudioRoot struct {
	Items []struct {
		Devices []spAudioDevice `json:"_items"`
	} `json:"SPAudioDataType"`
}

type spAudioDevice struct {
	Name          string `json:"_name"`
	Manufacturer  string `json:"coreaudio_device_manufacturer"`
	Transport     string `json:"coreaudio_device_transport"`
	SampleRate    int    `json:"coreaudio_device_srate"`
	OutputCh      int    `json:"coreaudio_device_output"`
	InputCh       int    `json:"coreaudio_device_input"`
	DefaultOutput string `json:"coreaudio_default_audio_output_device"`
	DefaultInput  string `json:"coreaudio_default_audio_input_device"`
}

func (b *darwinBackend) listDevices(ctx context.Context) (outputs, inputs []domain.AudioDevice, err error) {
	raw, err := runCommand(ctx, "system_profiler", "SPAudioDataType", "-json")
	if err != nil {
		return nil, nil, fmt.Errorf("system_profiler: %w", err)
	}
	var root spAudioRoot
	if err := json.Unmarshal(raw, &root); err != nil {
		return nil, nil, fmt.Errorf("parse SPAudioDataType: %w", err)
	}
	avIdx := b.avFoundationInputMap(ctx)
	for _, group := range root.Items {
		for _, dev := range group.Devices {
			name := strings.TrimSpace(dev.Name)
			if name == "" {
				continue
			}
			transport := normalizeTransport(dev.Transport)
			if dev.OutputCh > 0 {
				outputs = append(outputs, domain.AudioDevice{
					ID:           "out:" + name,
					Name:         name,
					Kind:         domain.AudioDeviceOutput,
					Default:      dev.DefaultOutput == "spaudio_yes",
					Manufacturer: strings.TrimSpace(dev.Manufacturer),
					Transport:    transport,
					SampleRate:   dev.SampleRate,
					Channels:     dev.OutputCh,
					AVIndex:      -1,
				})
			}
			if dev.InputCh > 0 {
				idx := -1
				if found, ok := avIdx[strings.ToLower(name)]; ok {
					idx = found
				}
				inputs = append(inputs, domain.AudioDevice{
					ID:           "in:" + name,
					Name:         name,
					Kind:         domain.AudioDeviceInput,
					Default:      dev.DefaultInput == "spaudio_yes",
					Manufacturer: strings.TrimSpace(dev.Manufacturer),
					Transport:    transport,
					SampleRate:   dev.SampleRate,
					Channels:     dev.InputCh,
					AVIndex:      idx,
				})
			}
		}
	}
	// Put default device first, then alphabetical.
	sortDevices := func(devs []domain.AudioDevice) {
		slices.SortStableFunc(devs, func(a, b domain.AudioDevice) int {
			if a.Default != b.Default {
				if a.Default {
					return -1
				}
				return 1
			}
			return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
		})
	}
	sortDevices(outputs)
	sortDevices(inputs)
	return outputs, inputs, nil
}

var reAVAudioLine = regexp.MustCompile(`\[(\d+)\]\s+(.+)$`)

func (b *darwinBackend) avFoundationInputMap(ctx context.Context) map[string]int {
	out := map[string]int{}
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		return out
	}
	raw, _ := runCommand(ctx, "ffmpeg", "-hide_banner", "-f", "avfoundation", "-list_devices", "true", "-i", "")
	inAudio := false
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.Contains(line, "AVFoundation audio devices:") {
			inAudio = true
			continue
		}
		if strings.Contains(line, "AVFoundation video devices:") {
			inAudio = false
			continue
		}
		if !inAudio {
			continue
		}
		if m := reAVAudioLine.FindStringSubmatch(strings.TrimSpace(line)); len(m) == 3 {
			if idx, err := strconv.Atoi(m[1]); err == nil {
				out[strings.ToLower(strings.TrimSpace(m[2]))] = idx
			}
		}
	}
	return out
}

func (b *darwinBackend) SetDefaultDevice(ctx context.Context, kind, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("device name is required")
	}
	isInput := strings.ToLower(strings.TrimSpace(kind)) == domain.AudioDeviceInput
	typ := "output"
	if isInput {
		typ = "input"
	}

	// Priority 1: SwitchAudioSource CLI (instant, ~10ms).
	if path, err := exec.LookPath("SwitchAudioSource"); err == nil && path != "" {
		out, err := runCommand(ctx, path, "-t", typ, "-s", name)
		if err != nil {
			return fmt.Errorf("SwitchAudioSource: %s (%w)", strings.TrimSpace(string(out)), err)
		}
		return nil
	}

	// Priority 2: Native macOS CoreAudio via /usr/bin/swift (zero external installs).
	if swiftPath, err := exec.LookPath("swift"); err == nil && swiftPath != "" {
		selector := "kAudioHardwarePropertyDefaultOutputDevice"
		scope := "kAudioDevicePropertyScopeOutput"
		if isInput {
			selector = "kAudioHardwarePropertyDefaultInputDevice"
			scope = "kAudioDevicePropertyScopeInput"
		}
		script := fmt.Sprintf(`
import CoreAudio
import Foundation

let target = CommandLine.arguments[1].lowercased()
var addr = AudioObjectPropertyAddress(
    mSelector: kAudioHardwarePropertyDevices,
    mScope: kAudioObjectPropertyScopeGlobal,
    mElement: kAudioObjectPropertyElementMain
)
var size: UInt32 = 0
guard AudioObjectGetPropertyDataSize(AudioObjectID(kAudioObjectSystemObject), &addr, 0, nil, &size) == noErr else {
    fputs("failed to query CoreAudio devices\n", stderr)
    exit(1)
}
let count = Int(size) / MemoryLayout<AudioDeviceID>.size
var devices = [AudioDeviceID](repeating: 0, count: count)
guard AudioObjectGetPropertyData(AudioObjectID(kAudioObjectSystemObject), &addr, 0, nil, &size, &devices) == noErr else {
    fputs("failed to read CoreAudio devices\n", stderr)
    exit(1)
}
var matched: AudioDeviceID = 0
for dev in devices {
    var streamAddr = AudioObjectPropertyAddress(
        mSelector: kAudioDevicePropertyStreams,
        mScope: %s,
        mElement: kAudioObjectPropertyElementMain
    )
    var streamSize: UInt32 = 0
    if AudioObjectGetPropertyDataSize(dev, &streamAddr, 0, nil, &streamSize) != noErr || streamSize == 0 {
        continue
    }
    var nameAddr = AudioObjectPropertyAddress(
        mSelector: kAudioDevicePropertyDeviceNameCFString,
        mScope: kAudioObjectPropertyScopeGlobal,
        mElement: kAudioObjectPropertyElementMain
    )
    var cfName: CFString = "" as CFString
    var nameSize = UInt32(MemoryLayout<CFString>.size)
    if AudioObjectGetPropertyData(dev, &nameAddr, 0, nil, &nameSize, &cfName) == noErr {
        let devName = (cfName as String).lowercased()
        if devName == target || devName.contains(target) {
            matched = dev
            if devName == target { break }
        }
    }
}
if matched == 0 {
    fputs("audio device not found: \(CommandLine.arguments[1])\n", stderr)
    exit(2)
}
var setAddr = AudioObjectPropertyAddress(
    mSelector: %s,
    mScope: kAudioObjectPropertyScopeGlobal,
    mElement: kAudioObjectPropertyElementMain
)
var devID = matched
let status = AudioObjectSetPropertyData(AudioObjectID(kAudioObjectSystemObject), &setAddr, 0, nil, UInt32(MemoryLayout<AudioDeviceID>.size), &devID)
if status != noErr {
    fputs("CoreAudio set default failed with OSStatus \(status)\n", stderr)
    exit(3)
}
`, scope, selector)
		out, err := runCommand(ctx, swiftPath, "-e", script, "--", name)
		if err != nil {
			msg := strings.TrimSpace(string(out))
			if msg != "" {
				return fmt.Errorf("switch %s device: %s", typ, msg)
			}
			return fmt.Errorf("switch %s device: %w", typ, err)
		}
		return nil
	}

	return errors.New("install SwitchAudioSource (`brew install switchaudio-osx`) or Xcode CLT swift to switch audio devices")
}

func (b *darwinBackend) listMedia(ctx context.Context) ([]domain.MediaApp, error) {
	var apps []domain.MediaApp
	seen := map[string]bool{}

	// Priority 1: media-control CLI (supports browsers, Spotify, Music, Podcasts, etc.).
	if path, err := exec.LookPath("media-control"); err == nil && path != "" {
		if raw, err := runCommand(ctx, path, "get"); err == nil {
			var mc struct {
				BundleID     string  `json:"bundleIdentifier"`
				Title        string  `json:"title"`
				Artist       string  `json:"artist"`
				Album        string  `json:"album"`
				Playing      bool    `json:"playing"`
				ElapsedTime  float64 `json:"elapsedTime"`
				Duration     float64 `json:"duration"`
				PlaybackRate float64 `json:"playbackRate"`
			}
			if json.Unmarshal(raw, &mc) == nil && (mc.Title != "" || mc.BundleID != "") {
				appName := bundleToAppName(mc.BundleID)
				state := domain.MediaStatePaused
				if mc.Playing || mc.PlaybackRate > 0 {
					state = domain.MediaStatePlaying
				}
				apps = append(apps, domain.MediaApp{
					ID:           "mc:" + strings.ToLower(appName),
					App:          appName,
					State:        state,
					Title:        strings.TrimSpace(mc.Title),
					Artist:       strings.TrimSpace(mc.Artist),
					Album:        strings.TrimSpace(mc.Album),
					PositionSec:  mc.ElapsedTime,
					DurationSec:  mc.Duration,
					Controllable: true,
					Source:       "media-control",
				})
				seen[strings.ToLower(appName)] = true
			}
		}
	}

	// Priority 2: nowplaying-cli (if installed).
	if len(apps) == 0 {
		if path, err := exec.LookPath("nowplaying-cli"); err == nil && path != "" {
			if raw, err := runCommand(ctx, path, "get", "title", "artist", "album", "playbackRate", "elapsedTime", "duration"); err == nil {
				lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
				get := func(i int) string {
					if i >= len(lines) {
						return ""
					}
					v := strings.TrimSpace(lines[i])
					if v == "null" || v == "(null)" {
						return ""
					}
					return v
				}
				title := get(0)
				artist := get(1)
				album := get(2)
				rate, _ := strconv.ParseFloat(get(3), 64)
				elapsed, _ := strconv.ParseFloat(get(4), 64)
				dur, _ := strconv.ParseFloat(get(5), 64)
				if title != "" || artist != "" {
					state := domain.MediaStatePaused
					if rate > 0 {
						state = domain.MediaStatePlaying
					}
					apps = append(apps, domain.MediaApp{
						ID:           "np:nowplaying",
						App:          "Now Playing",
						State:        state,
						Title:        title,
						Artist:       artist,
						Album:        album,
						PositionSec:  elapsed,
						DurationSec:  dur,
						Controllable: true,
						Source:       "nowplaying-cli",
					})
				}
			}
		}
	}

	// Priority 3: Built-in zero-dependency query of already-running players.
	// Query process names first so AppleScript never compiles dictionaries for
	// uninstalled apps and never launches closed apps.
	running := b.runningApps(ctx)
	for _, player := range []string{"Music", "Spotify", "TV", "VLC", "QuickTime Player"} {
		if !running[strings.ToLower(player)] || seen[strings.ToLower(player)] {
			continue
		}
		if m, ok := b.queryAppleScriptPlayer(ctx, player); ok {
			apps = append(apps, m)
			seen[strings.ToLower(player)] = true
		}
	}
	for _, pName := range []string{"QuickTime Player", "Podcasts", "IINA", "OBS", "Safari", "Google Chrome", "Arc", "Brave Browser", "Zen", "Firefox", "Discord"} {
		key := strings.ToLower(pName)
		if !running[key] || seen[key] {
			continue
		}
		seen[key] = true
		apps = append(apps, domain.MediaApp{
			ID:           "app:" + key,
			App:          pName,
			State:        domain.MediaStateRunning,
			Title:        "Media-capable app running",
			Controllable: false,
			Source:       "running-app",
		})
	}

	// Playing first, then paused, then stopped, then running-app.
	rank := func(m domain.MediaApp) int {
		switch m.State {
		case domain.MediaStatePlaying:
			return 0
		case domain.MediaStatePaused:
			return 1
		case domain.MediaStateStopped:
			return 2
		default:
			return 3
		}
	}
	slices.SortStableFunc(apps, func(a, b domain.MediaApp) int {
		if ra, rb := rank(a), rank(b); ra != rb {
			return ra - rb
		}
		if a.Controllable != b.Controllable {
			if a.Controllable {
				return -1
			}
			return 1
		}
		return strings.Compare(strings.ToLower(a.App), strings.ToLower(b.App))
	})
	return apps, nil
}

func (b *darwinBackend) runningApps(ctx context.Context) map[string]bool {
	out := map[string]bool{}
	raw, err := runCommand(ctx, "osascript", "-e", `tell application "System Events" to get name of every process whose background only is false`)
	if err != nil {
		return out
	}
	for _, part := range strings.Split(strings.TrimSpace(string(raw)), ",") {
		if name := strings.ToLower(strings.TrimSpace(part)); name != "" {
			out[name] = true
		}
	}
	return out
}

func (b *darwinBackend) queryAppleScriptPlayer(ctx context.Context, appName string) (domain.MediaApp, bool) {
	var script string
	switch appName {
	case "Music":
		script = `tell application "Music"
set st to (player state as string)
set tName to ""
set tArt to ""
set tAlb to ""
set tPos to 0
set tDur to 0
if st is not "stopped" then
	try
		set tName to name of current track
		set tArt to artist of current track
		set tAlb to album of current track
		set tDur to duration of current track
		set tPos to player position
	end try
end if
return st & tab & tName & tab & tArt & tab & tAlb & tab & tPos & tab & tDur
end tell`
	case "Spotify":
		script = `tell application "Spotify"
set st to (player state as string)
set tName to ""
set tArt to ""
set tAlb to ""
set tPos to 0
set tDur to 0
if st is not "stopped" then
	try
		set tName to name of current track
		set tArt to artist of current track
		set tAlb to album of current track
		set tDur to (duration of current track) / 1000
		set tPos to player position
	end try
end if
return st & tab & tName & tab & tArt & tab & tAlb & tab & tPos & tab & tDur
end tell`
	case "TV":
		script = `tell application "TV"
set st to (player state as string)
set tName to ""
if st is not "stopped" then
	try
		set tName to name of current track
	end try
end if
return st & tab & tName & tab & "" & tab & "" & tab & 0 & tab & 0
end tell`
	case "VLC":
		script = `tell application "VLC"
set st to "paused"
if playing then set st to "playing"
set tName to ""
set tPos to 0
set tDur to 0
try
	set tName to name of current item
	set tDur to duration of current item
	set tPos to current time
end try
return st & tab & tName & tab & "" & tab & "" & tab & tPos & tab & tDur
end tell`
	case "QuickTime Player":
		script = `tell application "QuickTime Player"
if (count of documents) is 0 then return ""
set d to front document
set st to "paused"
if playing of d then set st to "playing"
return st & tab & (name of d) & tab & "" & tab & "" & tab & (current time of d) & tab & (duration of d)
end tell`
	default:
		return domain.MediaApp{}, false
	}
	raw, err := runCommand(ctx, "osascript", "-e", script)
	if err != nil {
		return domain.MediaApp{}, false
	}
	line := strings.TrimSpace(string(raw))
	if line == "" {
		return domain.MediaApp{}, false
	}
	cols := strings.Split(line, "\t")
	if len(cols) < 6 {
		return domain.MediaApp{}, false
	}
	pos, _ := strconv.ParseFloat(strings.TrimSpace(cols[4]), 64)
	dur, _ := strconv.ParseFloat(strings.TrimSpace(cols[5]), 64)
	return domain.MediaApp{
		ID:           "app:" + strings.ToLower(appName),
		App:          appName,
		State:        normalizeMediaState(cols[0]),
		Title:        strings.TrimSpace(cols[1]),
		Artist:       strings.TrimSpace(cols[2]),
		Album:        strings.TrimSpace(cols[3]),
		PositionSec:  pos,
		DurationSec:  dur,
		Controllable: true,
		Source:       "applescript",
	}, true
}

// nowPlayingTools control whatever plays now, browsers too. The first one that works is used.
var nowPlayingTools = []struct {
	name  string
	verbs map[string]string
}{
	{"media-control", map[string]string{
		domain.MediaOpPlayPause: "toggle-play-pause",
		domain.MediaOpPlay:      "play",
		domain.MediaOpPause:     "pause",
		domain.MediaOpNext:      "next-track",
		domain.MediaOpPrev:      "previous-track",
		domain.MediaOpStop:      "stop",
	}},
	{"nowplaying-cli", map[string]string{
		domain.MediaOpPlayPause: "togglePlayPause",
		domain.MediaOpPlay:      "play",
		domain.MediaOpPause:     "pause",
		domain.MediaOpNext:      "next",
		domain.MediaOpPrev:      "previous",
		domain.MediaOpStop:      "pause",
	}},
}

// scriptablePlayer is true for the players that appleScriptForMediaOp knows.
func scriptablePlayer(app string) bool {
	switch strings.ToLower(strings.TrimSpace(app)) {
	case "music", "spotify", "tv", "vlc", "quicktime player":
		return true
	}
	return false
}

func (b *darwinBackend) MediaControl(ctx context.Context, app, op string) (string, error) {
	op = strings.ToLower(strings.TrimSpace(op))
	app = strings.TrimSpace(app)

	// Every app but the scriptable players is reached through what macOS calls Now Playing.
	var toolErr error
	if app == "" || !scriptablePlayer(app) {
		for _, tool := range nowPlayingTools {
			path, err := exec.LookPath(tool.name)
			if err != nil || path == "" {
				continue
			}
			verb := tool.verbs[op]
			if verb == "" {
				return "", fmt.Errorf("unsupported media action %q", op)
			}
			out, err := runCommand(ctx, path, verb)
			if err == nil {
				return fmt.Sprintf("Media %s via %s", op, tool.name), nil
			}
			toolErr = fmt.Errorf("%s %s: %s (%w)", tool.name, verb, strings.TrimSpace(string(out)), err)
		}
	}

	// Direct AppleScript control of a running player.
	target := app
	if target == "" {
		apps, _ := b.listMedia(ctx)
		for _, m := range apps {
			if m.Controllable {
				target = m.App
				break
			}
		}
	}
	if toolErr != nil && !scriptablePlayer(target) {
		return "", toolErr
	}
	if target == "" {
		return "", errors.New("no controllable media player running (start Music, Spotify, VLC, QuickTime, or install media-control)")
	}
	script, err := appleScriptForMediaOp(target, op)
	if err != nil {
		return "", err
	}
	if out, err := runCommand(ctx, "osascript", "-e", script); err != nil {
		return "", fmt.Errorf("%s %s: %s (%w)", target, op, strings.TrimSpace(string(out)), err)
	}
	return fmt.Sprintf("%s: %s", target, op), nil
}

func appleScriptForMediaOp(app, op string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(app)) {
	case "music", "spotify", "tv":
		realApp := map[string]string{"music": "Music", "spotify": "Spotify", "tv": "TV"}[strings.ToLower(strings.TrimSpace(app))]
		verb := ""
		switch op {
		case domain.MediaOpPlayPause:
			verb = "playpause"
		case domain.MediaOpPlay:
			verb = "play"
		case domain.MediaOpPause:
			verb = "pause"
		case domain.MediaOpNext:
			verb = "next track"
		case domain.MediaOpPrev:
			verb = "previous track"
		case domain.MediaOpStop:
			if realApp == "Spotify" {
				verb = "pause"
			} else {
				verb = "stop"
			}
		default:
			return "", fmt.Errorf("unsupported media action %q", op)
		}
		return fmt.Sprintf(`tell application %q to %s`, realApp, verb), nil
	case "vlc":
		verb := map[string]string{
			domain.MediaOpPlayPause: "play",
			domain.MediaOpPlay:      "play",
			domain.MediaOpPause:     "play",
			domain.MediaOpNext:      "next",
			domain.MediaOpPrev:      "previous",
			domain.MediaOpStop:      "stop",
		}[op]
		if verb == "" {
			return "", fmt.Errorf("unsupported media action %q", op)
		}
		return fmt.Sprintf(`tell application "VLC" to %s`, verb), nil
	case "quicktime player":
		verb := map[string]string{
			domain.MediaOpPlayPause: "if playing of front document then\npause front document\nelse\nplay front document\nend if",
			domain.MediaOpPlay:      "play front document",
			domain.MediaOpPause:     "pause front document",
			domain.MediaOpStop:      "stop front document",
		}[op]
		if verb == "" {
			return "", fmt.Errorf("QuickTime Player does not support %q", op)
		}
		return fmt.Sprintf("tell application \"QuickTime Player\"\n%s\nend tell", verb), nil
	default:
		return "", fmt.Errorf("%s requires `media-control` (`brew install media-control`) for remote playback controls", app)
	}
}

func (b *darwinBackend) DetectDictation(cfg DictationConfig) domain.DictationCapability {
	return detectDictationCapability("darwin", cfg)
}

func (b *darwinBackend) StartRecording(ctx context.Context, device, wavPath string) (*Recorder, error) {
	if path, err := exec.LookPath("ffmpeg"); err == nil && path != "" {
		inputSpec := ":default"
		if strings.TrimSpace(device) != "" {
			avMap := b.avFoundationInputMap(ctx)
			if idx, ok := avMap[strings.ToLower(strings.TrimSpace(device))]; ok {
				inputSpec = fmt.Sprintf(":%d", idx)
			}
		}
		cmd := startCommand(ctx, path,
			"-hide_banner", "-loglevel", "error", "-y",
			"-f", "avfoundation", "-i", inputSpec,
			"-ac", "1", "-ar", "16000", wavPath,
		)
		stdin, err := cmd.StdinPipe()
		if err != nil {
			return nil, err
		}
		return newRecorder(cmd, stdin, "ffmpeg", device, wavPath)
	}
	if path, err := exec.LookPath("rec"); err == nil && path != "" {
		cmd := startCommand(ctx, path, "-q", "-c", "1", "-r", "16000", wavPath)
		return newRecorder(cmd, nil, "rec", device, wavPath)
	}
	return nil, errors.New("no audio recorder found: install ffmpeg (`brew install ffmpeg`) or sox (`brew install sox`)")
}

func (b *darwinBackend) Transcribe(ctx context.Context, cfg DictationConfig, wavPath string) (string, string, error) {
	return transcribeAudio(ctx, cfg, wavPath)
}

func normalizeMediaState(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "playing":
		return domain.MediaStatePlaying
	case "paused":
		return domain.MediaStatePaused
	case "stopped":
		return domain.MediaStateStopped
	default:
		return domain.MediaStateRunning
	}
}

func bundleToAppName(bundle string) string {
	bundle = strings.TrimSpace(bundle)
	if bundle == "" {
		return "Now Playing"
	}
	parts := strings.Split(bundle, ".")
	last := parts[len(parts)-1]
	if last == "" {
		return bundle
	}
	return strings.ToUpper(last[:1]) + last[1:]
}
