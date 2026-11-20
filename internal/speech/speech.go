// Package speech reads text aloud and turns recorded speech into text, on
// this Mac. Installed speech models (catalog items with Speech set) run with
// sherpa-onnx's command-line programs, one run per request; the Mac's own
// voices (the say command) need nothing installed.
package speech

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gbdubs/offline-internet/catalog"
	"github.com/gbdubs/offline-internet/internal/library"
)

// System is the model id of the Mac's own voices.
const System = "system"

// MaxText is the longest text read in one request; callers split longer text.
const MaxText = 4000

// MaxAudio is the largest recording accepted for dictation (about ten
// minutes of 16 kHz mono audio).
const MaxAudio = 24 << 20

type Engine struct {
	Lib *library.Library

	runs chan struct{} // limits how many helper programs run at once

	mu        sync.Mutex
	sysVoices []Voice
}

func NewEngine(lib *library.Library) *Engine {
	return &Engine{Lib: lib, runs: make(chan struct{}, 2)}
}

// Voice is one voice that can read aloud.
type Voice struct {
	ID    string `json:"id"` // model:sid, or system:Name ("system:" is the Mac's default voice)
	Name  string `json:"name"`
	Lang  string `json:"lang"`
	Model string `json:"model"`
	Group string `json:"group"` // the model's title, for grouping in a list
}

// Recognizer is an installed dictation model.
type Recognizer struct {
	ID        string   `json:"id"`
	Title     string   `json:"title"`
	Languages []string `json:"languages"`
}

type Status struct {
	Voices      []Voice      `json:"voices"`
	Recognizers []Recognizer `json:"recognizers"`
	// Voice and Dictation are what is used when a request names none.
	Voice     string  `json:"voice"`
	Dictation string  `json:"dictation"`
	Rate      float64 `json:"rate"`
	// Runtime is false when this copy of Ark lacks the speech programs, so
	// only the Mac's own voices work.
	Runtime bool `json:"runtime"`
}

func (e *Engine) Status() Status {
	st := Status{Voices: e.Voices(), Recognizers: e.Recognizers(), Runtime: e.hasRuntime()}
	st.Voice = e.defaultVoice(st.Voices)
	st.Dictation = e.defaultRecognizer(st.Recognizers)
	st.Rate = e.rate()
	return st
}

func (e *Engine) bin(name string) string { return filepath.Join(e.Lib.RuntimeDir(), "speech", name) }

func (e *Engine) hasRuntime() bool {
	_, err := os.Stat(e.bin("sherpa-onnx-offline"))
	return err == nil
}

func (e *Engine) rate() float64 {
	r := e.Lib.Settings().SpeechRate
	if r < 0.5 || r > 2 {
		return 1
	}
	return r
}

type model struct {
	id, title string
	dir       string
	info      *catalog.SpeechInfo
}

func (e *Engine) models(task string) []model {
	var out []model
	for _, in := range e.Lib.List() {
		if in.Item == nil || in.Item.Speech == nil || in.Item.Speech.Task != task {
			continue
		}
		out = append(out, model{id: in.ID, title: in.Item.Title, dir: filepath.Join(e.Lib.ContentDir(catalog.KindModel), in.ID), info: in.Item.Speech})
	}
	// Larger models come first: they sound better and recognise more.
	rank := map[string]int{"kokoro": 0, "kitten": 1, "nemo_transducer": 0, "whisper": 1}
	sort.SliceStable(out, func(i, j int) bool { return rank[out[i].info.Engine] < rank[out[j].info.Engine] })
	return out
}

func (e *Engine) findModel(task, id string) (model, bool) {
	for _, m := range e.models(task) {
		if m.id == id {
			return m, true
		}
	}
	return model{}, false
}

// Voices lists installed voices, then the Mac's own.
func (e *Engine) Voices() []Voice {
	out := []Voice{}
	if e.hasRuntime() {
		for _, m := range e.models("tts") {
			for _, v := range m.info.Voices {
				out = append(out, Voice{ID: m.id + ":" + strconv.Itoa(v.SID), Name: v.Name, Lang: v.Lang, Model: m.id, Group: m.title})
			}
		}
	}
	return append(out, e.systemVoices()...)
}

// systemVoices lists the Mac's voices, starting with its default.
func (e *Engine) systemVoices() []Voice {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.sysVoices != nil {
		return e.sysVoices
	}
	e.sysVoices = []Voice{}
	if runtime.GOOS != "darwin" {
		return e.sysVoices
	}
	out, err := exec.Command("say", "-v", "?").Output()
	if err != nil {
		return e.sysVoices
	}
	e.sysVoices = append([]Voice{{ID: System + ":", Name: "Mac default voice", Model: System, Group: "This Mac's voices"}}, parseSayVoices(out)...)
	return e.sysVoices
}

// parseSayVoices reads `say -v ?`, whose lines look like
// "Daniel (Enhanced)   en_GB    # Hello! My name is Daniel."
func parseSayVoices(b []byte) []Voice {
	var out []Voice
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		line, _, _ := strings.Cut(sc.Text(), "#")
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		lang := f[len(f)-1]
		name := strings.Join(f[:len(f)-1], " ")
		if !strings.Contains(lang, "_") && !strings.Contains(lang, "-") {
			continue
		}
		out = append(out, Voice{ID: System + ":" + name, Name: name, Lang: strings.ReplaceAll(lang, "_", "-"), Model: System, Group: "This Mac's voices"})
	}
	return out
}

func (e *Engine) defaultVoice(voices []Voice) string {
	want := e.Lib.Settings().Voice
	for _, v := range voices {
		if v.ID == want {
			return want
		}
	}
	if len(voices) > 0 {
		return voices[0].ID
	}
	return ""
}

// Recognizers lists installed dictation models, best first.
func (e *Engine) Recognizers() []Recognizer {
	out := []Recognizer{}
	if !e.hasRuntime() {
		return out
	}
	for _, m := range e.models("stt") {
		out = append(out, Recognizer{ID: m.id, Title: m.title, Languages: m.info.Languages})
	}
	return out
}

func (e *Engine) defaultRecognizer(rs []Recognizer) string {
	want := e.Lib.Settings().Dictation
	for _, r := range rs {
		if r.ID == want {
			return want
		}
	}
	if len(rs) > 0 {
		return rs[0].ID
	}
	return ""
}

func threads() int { return max(1, min(8, runtime.NumCPU()/2)) }

// Speak reads text aloud with a voice ("" for the default) at a rate (0 for
// the saved rate; 1 is normal speed) and returns a WAV file.
func (e *Engine) Speak(ctx context.Context, voiceID, text string, rate float64) ([]byte, error) {
	text = cleanText(text)
	if text == "" {
		return nil, errors.New("there is nothing to read")
	}
	if len([]rune(text)) > MaxText {
		return nil, fmt.Errorf("read at most %d characters at a time", MaxText)
	}
	if rate == 0 {
		rate = e.rate()
	}
	rate = max(0.5, min(2, rate))
	if voiceID == "" {
		voiceID = e.defaultVoice(e.Voices())
	}
	if voiceID == "" {
		return nil, errors.New("no voice is available; add one under Get Content → Voices & Dictation")
	}
	modelID, sid, _ := strings.Cut(voiceID, ":")
	tmp, err := os.MkdirTemp("", "ark-speak-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	out := filepath.Join(tmp, "speech.wav")
	var cmd *exec.Cmd
	if modelID == System {
		args := []string{"-o", out, "--data-format=LEI16@22050", "-r", strconv.Itoa(int(180 * rate))}
		if sid != "" {
			args = append(args, "-v", sid)
		}
		cmd = exec.CommandContext(ctx, "say", args...)
		cmd.Stdin = strings.NewReader(text)
	} else {
		m, ok := e.findModel("tts", modelID)
		if !ok {
			return nil, fmt.Errorf("the voice %s is not installed", voiceID)
		}
		n, err := strconv.Atoi(sid)
		if err != nil {
			return nil, fmt.Errorf("unknown voice %s", voiceID)
		}
		args, err := ttsArgs(m, n, rate, out)
		if err != nil {
			return nil, err
		}
		// A leading dash would be read as an option.
		cmd = exec.CommandContext(ctx, e.bin("sherpa-onnx-offline-tts"), append(args, strings.TrimLeft(text, "-"))...)
	}
	if err := e.run(ctx, cmd); err != nil {
		return nil, err
	}
	b, err := os.ReadFile(out)
	if err != nil || len(b) < 44 {
		return nil, errors.New("the voice made no sound")
	}
	return b, nil
}

// cleanText keeps what can be spoken: control characters become spaces.
func cleanText(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 32 || r == 0x7f {
			return ' '
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

func ttsArgs(m model, sid int, rate float64, out string) ([]string, error) {
	var voice *catalog.Voice
	for i := range m.info.Voices {
		if m.info.Voices[i].SID == sid {
			voice = &m.info.Voices[i]
		}
	}
	if voice == nil {
		return nil, fmt.Errorf("%s has no voice %d", m.title, sid)
	}
	p := func(name string) string { return filepath.Join(m.dir, name) }
	model, err := firstMatch(m.dir, "model*.onnx")
	if err != nil {
		return nil, err
	}
	scale := strconv.FormatFloat(1/rate, 'f', 3, 64)
	args := []string{"--num-threads=" + strconv.Itoa(threads()), "--sid=" + strconv.Itoa(sid), "--output-filename=" + out}
	switch m.info.Engine {
	case "kokoro":
		args = append(args, "--kokoro-model="+model, "--kokoro-voices="+p("voices.bin"), "--kokoro-tokens="+p("tokens.txt"),
			"--kokoro-data-dir="+p("espeak-ng-data"), "--kokoro-length-scale="+scale)
		lang, lexicon := kokoroLang(voice.Lang)
		args = append(args, "--kokoro-lang="+lang)
		if lexicon != "" {
			args = append(args, "--kokoro-lexicon="+p(lexicon))
		}
	case "kitten":
		args = append(args, "--kitten-model="+model, "--kitten-voices="+p("voices.bin"), "--kitten-tokens="+p("tokens.txt"),
			"--kitten-data-dir="+p("espeak-ng-data"), "--kitten-length-scale="+scale)
	default:
		return nil, fmt.Errorf("Ark doesn't know how to run %s voices", m.info.Engine)
	}
	return args, nil
}

// kokoroLang gives the espeak-ng language for a voice and, for English, the
// pronunciation list that matches its accent.
func kokoroLang(tag string) (lang, lexicon string) {
	switch strings.ToLower(tag) {
	case "en-us", "en":
		return "en-us", "lexicon-us-en.txt"
	case "en-gb":
		return "en-gb-x-rp", "lexicon-gb-en.txt"
	case "fr-fr":
		return "fr", ""
	}
	return strings.ToLower(tag), ""
}

// Transcribe turns a WAV recording into text with a dictation model ("" for
// the default).
func (e *Engine) Transcribe(ctx context.Context, modelID string, wav []byte) (string, error) {
	if len(wav) < 44 || string(wav[:4]) != "RIFF" || string(wav[8:12]) != "WAVE" {
		return "", errors.New("the recording must be a WAV file")
	}
	if len(wav) > MaxAudio {
		return "", errors.New("the recording is too long; record less at a time")
	}
	wav, err := plainWAV(wav)
	if err != nil {
		return "", err
	}
	if !e.hasRuntime() {
		return "", errors.New("this copy of Ark doesn't include the speech programs")
	}
	if modelID == "" {
		modelID = e.defaultRecognizer(e.Recognizers())
	}
	if modelID == "" {
		return "", errors.New("no dictation model is installed; add one under Get Content → Voices & Dictation")
	}
	m, ok := e.findModel("stt", modelID)
	if !ok {
		return "", fmt.Errorf("the dictation model %s is not installed", modelID)
	}
	args, err := sttArgs(m)
	if err != nil {
		return "", err
	}
	tmp, err := os.MkdirTemp("", "ark-dictate-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	in := filepath.Join(tmp, "speech.wav")
	if err := os.WriteFile(in, wav, 0o600); err != nil {
		return "", err
	}
	var stdout bytes.Buffer
	cmd := exec.CommandContext(ctx, e.bin("sherpa-onnx-offline"), append(args, in)...)
	cmd.Stdout = &stdout
	if err := e.run(ctx, cmd); err != nil {
		return "", err
	}
	return parseTranscript(stdout.Bytes()), nil
}

// plainWAV rewrites a 16-bit PCM WAV file in the simplest form, which is the
// only one sherpa-onnx reads: a 16-byte format chunk, one channel (stereo is
// mixed down), and no other chunks.
func plainWAV(b []byte) ([]byte, error) {
	bad := errors.New("the recording must be 16-bit PCM WAV audio")
	var channels, bits uint16
	var rate uint32
	var data []byte
	for p := 12; p+8 <= len(b); {
		id, size := string(b[p:p+4]), int(binary.LittleEndian.Uint32(b[p+4:p+8]))
		body := b[p+8 : min(len(b), p+8+size)]
		switch id {
		case "fmt ":
			if len(body) < 16 {
				return nil, bad
			}
			format := binary.LittleEndian.Uint16(body[0:2])
			if format == 0xFFFE && len(body) >= 26 { // WAVE_FORMAT_EXTENSIBLE names the real format in its subformat
				format = binary.LittleEndian.Uint16(body[24:26])
			}
			if format != 1 {
				return nil, bad
			}
			channels, rate, bits = binary.LittleEndian.Uint16(body[2:4]), binary.LittleEndian.Uint32(body[4:8]), binary.LittleEndian.Uint16(body[14:16])
		case "data":
			data = body
		}
		p += 8 + size + size%2
	}
	if bits != 16 || channels == 0 || rate == 0 || data == nil {
		return nil, bad
	}
	frames := len(data) / (2 * int(channels))
	out := make([]byte, 44+frames*2)
	copy(out, "RIFF")
	binary.LittleEndian.PutUint32(out[4:], uint32(36+frames*2))
	copy(out[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(out[16:], 16)
	binary.LittleEndian.PutUint16(out[20:], 1)
	binary.LittleEndian.PutUint16(out[22:], 1)
	binary.LittleEndian.PutUint32(out[24:], rate)
	binary.LittleEndian.PutUint32(out[28:], rate*2)
	binary.LittleEndian.PutUint16(out[32:], 2)
	binary.LittleEndian.PutUint16(out[34:], 16)
	copy(out[36:], "data")
	binary.LittleEndian.PutUint32(out[40:], uint32(frames*2))
	for i := 0; i < frames; i++ {
		sum := 0
		for c := 0; c < int(channels); c++ {
			sum += int(int16(binary.LittleEndian.Uint16(data[(i*int(channels)+c)*2:])))
		}
		binary.LittleEndian.PutUint16(out[44+i*2:], uint16(int16(sum/int(channels))))
	}
	return out, nil
}

func sttArgs(m model) ([]string, error) {
	args := []string{"--num-threads=" + strconv.Itoa(threads())}
	find := func(pattern string) (string, error) { return firstMatch(m.dir, pattern) }
	switch m.info.Engine {
	case "whisper":
		enc, err1 := find("*encoder.int8.onnx")
		dec, err2 := find("*decoder.int8.onnx")
		tok, err3 := find("*tokens.txt")
		if err := errors.Join(err1, err2, err3); err != nil {
			return nil, err
		}
		return append(args, "--whisper-encoder="+enc, "--whisper-decoder="+dec, "--tokens="+tok, "--whisper-task=transcribe"), nil
	case "nemo_transducer":
		enc, err1 := find("encoder*.onnx")
		dec, err2 := find("decoder*.onnx")
		join, err3 := find("joiner*.onnx")
		tok, err4 := find("tokens.txt")
		if err := errors.Join(err1, err2, err3, err4); err != nil {
			return nil, err
		}
		return append(args, "--model-type=nemo_transducer", "--encoder="+enc, "--decoder="+dec, "--joiner="+join, "--tokens="+tok), nil
	}
	return nil, fmt.Errorf("Ark doesn't know how to run %s dictation", m.info.Engine)
}

// parseTranscript takes the text from sherpa-onnx-offline's output, which
// prints one JSON object for each file.
func parseTranscript(out []byte) string {
	var parts []string
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 1<<20), 8<<20)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 || line[0] != '{' {
			continue
		}
		var r struct {
			Text string `json:"text"`
		}
		if json.Unmarshal(line, &r) == nil && strings.TrimSpace(r.Text) != "" {
			parts = append(parts, strings.TrimSpace(r.Text))
		}
	}
	return strings.Join(parts, " ")
}

func firstMatch(dir, pattern string) (string, error) {
	m, _ := filepath.Glob(filepath.Join(dir, pattern))
	for _, p := range m {
		if !strings.HasPrefix(filepath.Base(p), "._") {
			return p, nil
		}
	}
	return "", fmt.Errorf("%s is missing from %s; try adding it again", pattern, filepath.Base(dir))
}

// run starts a helper program, waiting for a free slot, and explains failures.
func (e *Engine) run(ctx context.Context, cmd *exec.Cmd) error {
	select {
	case e.runs <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-e.runs }()
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	cmd.WaitDelay = 2 * time.Second
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		msg := strings.TrimSpace(stderr.String())
		if len(msg) > 400 {
			msg = msg[len(msg)-400:]
		}
		return fmt.Errorf("speech failed: %v %s", err, msg)
	}
	return nil
}
