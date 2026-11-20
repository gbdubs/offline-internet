package speech

import (
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gbdubs/offline-internet/catalog"
	"github.com/gbdubs/offline-internet/internal/library"
)

// install records a speech model from the real catalog, with empty files.
func install(t *testing.T, l *library.Library, id string, files ...string) {
	t.Helper()
	it := testCatalog(t).Item(id)
	if it == nil || it.Speech == nil {
		t.Fatalf("%s is not a speech model in the catalog", id)
	}
	var fs []library.File
	for _, f := range files {
		p := filepath.Join(l.ContentDir(catalog.KindModel), id, f)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte("x"), 0o644)
		rel, _ := filepath.Rel(l.Dir, p)
		fs = append(fs, library.File{Path: rel, Size: 1})
	}
	if err := l.Put(&library.Installed{ID: id, Item: it, Files: fs}); err != nil {
		t.Fatal(err)
	}
}

func testCatalog(t *testing.T) *catalog.Catalog {
	t.Helper()
	snap, err := catalog.LoadSnapshot(nil)
	if err != nil {
		t.Fatal(err)
	}
	c, err := catalog.Load("", snap)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func fakeRuntime(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "speech"), 0o755)
	os.WriteFile(filepath.Join(dir, "speech", "sherpa-onnx-offline"), []byte("#!/bin/sh\n"), 0o755)
	t.Setenv("ARK_RUNTIME", dir)
}

func TestVoicesAndDefaults(t *testing.T) {
	fakeRuntime(t)
	l, _ := library.Open(t.TempDir())
	e := NewEngine(l)
	e.sysVoices = []Voice{} // keep the test independent of this Mac's voices
	if st := e.Status(); len(st.Voices) != 0 || st.Voice != "" || st.Dictation != "" || st.Rate != 1 {
		t.Fatalf("empty library: %+v", st)
	}
	install(t, l, "voice-kitten", "model.int8.onnx")
	install(t, l, "voice-kokoro", "model.int8.onnx")
	install(t, l, "dictation-whisper-base", "base-encoder.int8.onnx")
	install(t, l, "dictation-parakeet", "encoder.int8.onnx")
	st := e.Status()
	if !strings.HasPrefix(st.Voice, "voice-kokoro:") {
		t.Errorf("the natural voice should be the default, got %q", st.Voice)
	}
	if st.Dictation != "dictation-parakeet" || len(st.Recognizers) != 2 {
		t.Errorf("dictation %q from %+v", st.Dictation, st.Recognizers)
	}
	l.UpdateSettings(func(s *library.Settings) {
		s.Voice, s.Dictation, s.SpeechRate = "voice-kitten:3", "dictation-whisper-base", 1.25
	})
	if st := e.Status(); st.Voice != "voice-kitten:3" || st.Dictation != "dictation-whisper-base" || st.Rate != 1.25 {
		t.Errorf("saved choices ignored: %+v", st)
	}
	l.UpdateSettings(func(s *library.Settings) { s.Voice = "voice-gone:1" })
	if st := e.Status(); !strings.HasPrefix(st.Voice, "voice-kokoro:") {
		t.Errorf("a removed voice should fall back to an installed one, got %q", st.Voice)
	}
}

func TestWithoutRuntimeOnlyMacVoices(t *testing.T) {
	t.Setenv("ARK_RUNTIME", t.TempDir())
	l, _ := library.Open(t.TempDir())
	e := NewEngine(l)
	e.sysVoices = []Voice{{ID: "system:", Model: System}}
	install(t, l, "voice-kokoro", "model.int8.onnx")
	install(t, l, "dictation-parakeet", "encoder.int8.onnx")
	st := e.Status()
	if st.Runtime || len(st.Recognizers) != 0 || len(st.Voices) != 1 || st.Voice != "system:" {
		t.Errorf("%+v", st)
	}
	if _, err := e.Transcribe(context.Background(), "", wavHeader()); err == nil {
		t.Error("dictation without the speech programs should fail")
	}
}

func TestTTSArgs(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "model.int8.onnx"), nil, 0o644)
	m := model{id: "voice-kokoro", title: "Kokoro", dir: dir, info: testCatalog(t).Item("voice-kokoro").Speech}
	args, err := ttsArgs(m, 26, 2, "/tmp/out.wav") // George, British
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{"--sid=26", "--kokoro-lang=en-gb-x-rp", "lexicon-gb-en.txt", "--kokoro-length-scale=0.500", "--output-filename=/tmp/out.wav", "--kokoro-data-dir=" + filepath.Join(dir, "espeak-ng-data")} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %s in %s", want, joined)
		}
	}
	args, _ = ttsArgs(m, 28, 1, "o.wav") // Dora, Spanish
	if joined := strings.Join(args, " "); !strings.Contains(joined, "--kokoro-lang=es") || strings.Contains(joined, "lexicon") {
		t.Errorf("Spanish: %s", joined)
	}
	if _, err := ttsArgs(m, 999, 1, "o.wav"); err == nil {
		t.Error("an unknown voice should fail")
	}
}

func TestSTTArgs(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"base-encoder.int8.onnx", "base-decoder.int8.onnx", "base-encoder.onnx", "base-tokens.txt"} {
		os.WriteFile(filepath.Join(dir, f), nil, 0o644)
	}
	args, err := sttArgs(model{dir: dir, info: &catalog.SpeechInfo{Task: "stt", Engine: "whisper"}})
	if err != nil {
		t.Fatal(err)
	}
	if j := strings.Join(args, " "); !strings.Contains(j, "--whisper-encoder="+filepath.Join(dir, "base-encoder.int8.onnx")) || !strings.Contains(j, "--tokens=") {
		t.Errorf("whisper: %s", j)
	}
	if _, err := sttArgs(model{dir: dir, info: &catalog.SpeechInfo{Task: "stt", Engine: "nemo_transducer"}}); err == nil {
		t.Error("missing transducer files should be reported")
	}
}

func TestParseTranscript(t *testing.T) {
	out := []byte("Started\n{\"lang\": \"en\", \"text\": \" Boil water for three minutes.\", \"tokens\": [\"x\"]}\n----\nnum threads: 4\n")
	if got := parseTranscript(out); got != "Boil water for three minutes." {
		t.Errorf("got %q", got)
	}
	if got := parseTranscript([]byte("nothing\n")); got != "" {
		t.Errorf("got %q", got)
	}
}

func TestParseSayVoices(t *testing.T) {
	vs := parseSayVoices([]byte("Albert              en_US    # Hello! My name is Albert.\nDaniel (Enhanced)   en_GB    # Hello! My name is Daniel.\n\nbroken\n"))
	if len(vs) != 2 || vs[1].ID != "system:Daniel (Enhanced)" || vs[1].Lang != "en-GB" || vs[0].Name != "Albert" {
		t.Errorf("%+v", vs)
	}
}

func TestSpeakRejectsBadInput(t *testing.T) {
	l, _ := library.Open(t.TempDir())
	e := NewEngine(l)
	e.sysVoices = []Voice{}
	ctx := context.Background()
	if _, err := e.Speak(ctx, "", " \n\t", 1); err == nil {
		t.Error("blank text should fail")
	}
	if _, err := e.Speak(ctx, "", strings.Repeat("a", MaxText+1), 1); err == nil {
		t.Error("over-long text should fail")
	}
	if _, err := e.Speak(ctx, "", "hello", 1); err == nil || !strings.Contains(err.Error(), "no voice") {
		t.Errorf("no voices: %v", err)
	}
	if _, err := e.Transcribe(ctx, "", []byte("not a wav file at all, just some bytes padding it out")); err == nil {
		t.Error("a non-WAV recording should fail")
	}
}

func wavHeader() []byte {
	b := make([]byte, 44)
	copy(b, "RIFF")
	copy(b[8:], "WAVE")
	return b
}

// With ARK_SPEECH_LIBRARY pointing at a library that has the speech programs
// and models, this reads a sentence aloud and transcribes it back.
func TestRoundTrip(t *testing.T) {
	root := os.Getenv("ARK_SPEECH_LIBRARY")
	if root == "" {
		t.Skip("set ARK_SPEECH_LIBRARY to a library with speech models to run")
	}
	l, err := library.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	e := NewEngine(l)
	ctx := context.Background()
	for _, voice := range []string{"voice-kokoro:3", "voice-kitten:1", "system:"} {
		wav, err := e.Speak(ctx, voice, "Boil water for three minutes before drinking it.", 1)
		if err != nil {
			t.Fatalf("%s: %v", voice, err)
		}
		for _, r := range e.Recognizers() {
			text, err := e.Transcribe(ctx, r.ID, wav)
			if err != nil {
				t.Fatalf("%s: %v", r.ID, err)
			}
			t.Logf("%s → %s: %q", voice, r.ID, text)
			if !strings.Contains(strings.ToLower(text), "boil water") {
				t.Errorf("%s → %s heard %q", voice, r.ID, text)
			}
		}
	}
}

// WAV files from other tools (afconvert, some browsers) use the extensible
// format header or extra chunks; they are rewritten in the plain form.
func TestPlainWAV(t *testing.T) {
	le := binary.LittleEndian
	fmtExt := make([]byte, 40)
	le.PutUint16(fmtExt[0:], 0xFFFE)
	le.PutUint16(fmtExt[2:], 2) // stereo
	le.PutUint32(fmtExt[4:], 16000)
	le.PutUint16(fmtExt[14:], 16)
	le.PutUint16(fmtExt[24:], 1) // PCM subformat
	samples := []int16{100, 300, -200, -400}
	data := make([]byte, 8)
	for i, v := range samples {
		le.PutUint16(data[i*2:], uint16(v))
	}
	var b []byte
	b = append(b, "RIFF\x00\x00\x00\x00WAVE"...)
	chunk := func(id string, body []byte) {
		b = append(b, id...)
		b = le.AppendUint32(b, uint32(len(body)))
		b = append(b, body...)
	}
	chunk("fmt ", fmtExt)
	chunk("LIST", []byte("odd")) // odd sizes are padded
	b = append(b, 0)
	chunk("data", data)
	out, err := plainWAV(b)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 48 || le.Uint32(out[16:]) != 16 || le.Uint16(out[22:]) != 1 || le.Uint32(out[24:]) != 16000 {
		t.Fatalf("header: % x", out[:44])
	}
	if a, c := int16(le.Uint16(out[44:])), int16(le.Uint16(out[46:])); a != 200 || c != -300 {
		t.Errorf("stereo mixed to %d, %d", a, c)
	}
	float := append([]byte{}, b...)
	le.PutUint16(float[12+8+24:], 3) // float samples
	if _, err := plainWAV(float); err == nil {
		t.Error("float audio should be refused")
	}
}
