package speech

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gbdubs/offline-internet/catalog"
)

// Samples let people hear each voice and see what each dictation model
// writes before downloading it. They are made by `ark speech-samples` and
// kept in web/samples, so Get Content can play them offline.
type Samples struct {
	// Voices maps a model id to one recording for each of its voices.
	Voices map[string][]VoiceSample `json:"voices"`
	// Clips are real recordings, and Wrote maps a dictation model id to
	// what it wrote for each clip, in order.
	Clips []Clip                `json:"clips"`
	Wrote map[string][]Dictated `json:"wrote"`
}

type VoiceSample struct {
	SID  int    `json:"sid"`
	File string `json:"file"`
}

type Clip struct {
	File  string `json:"file"`
	Label string `json:"label"`
	Said  string `json:"said"`
}

type Dictated struct {
	Text    string  `json:"text"`
	Seconds float64 `json:"seconds"` // time to transcribe on the Mac that made the samples
}

// SampleText is what every voice reads, by language: a numeral, a date-like
// figure and a long word show how each voice handles them.
var SampleText = map[string]string{
	"en": "Boil water for at least 1 minute before drinking it. Above 2,000 meters, boil it for 3 minutes, then let it cool in a clean, covered container.",
	"es": "Hierva el agua durante al menos 1 minuto antes de beberla. A más de 2.000 metros, hiérvala durante 3 minutos y déjela enfriar en un recipiente limpio y tapado.",
	"fr": "Faites bouillir l'eau pendant au moins 1 minute avant de la boire. Au-dessus de 2 000 mètres, faites-la bouillir 3 minutes, puis laissez-la refroidir dans un récipient propre et couvert.",
	"it": "Fai bollire l'acqua per almeno 1 minuto prima di berla. Sopra i 2.000 metri, falla bollire per 3 minuti, poi lasciala raffreddare in un contenitore pulito e coperto.",
	"pt": "Ferva a água por pelo menos 1 minuto antes de bebê-la. Acima de 2.000 metros, ferva por 3 minutos e deixe esfriar em um recipiente limpo e tampado.",
	"hi": "पीने से पहले पानी को कम से कम 1 मिनट तक उबालें। 2,000 मीटर से ऊपर, इसे 3 मिनट तक उबालें, फिर किसी साफ़ और ढके बर्तन में ठंडा होने दें।",
}

// SampleClips are LibriSpeech recordings (CC BY 4.0) of LibriVox audiobooks.
var SampleClips = []Clip{
	{File: "dictation-phone.m4a", Label: "A phone-quality recording with a name in it",
		Said: "Yet these thoughts affected Hester Prynne less with hope than apprehension."},
	{File: "dictation-long.m4a", Label: "A long sentence read aloud",
		Said: "God, as a direct consequence of the sin which man thus punished, had given her a lovely child, whose place was on that same dishonored bosom, to connect her parent forever with the race and descent of mortals, and to be finally a blessed soul in heaven."},
}

func sampleText(lang string) string {
	base, _, _ := strings.Cut(strings.ToLower(lang), "-")
	return SampleText[base]
}

// MakeSamples records every voice of the given speech models and transcribes
// the sample clips (already in dir) with every dictation model, writing the
// recordings and samples.json into dir. It needs macOS's afconvert.
func (e *Engine) MakeSamples(ctx context.Context, items []*catalog.Item, dir string) error {
	out := Samples{Voices: map[string][]VoiceSample{}, Clips: SampleClips, Wrote: map[string][]Dictated{}}
	tmp, err := os.MkdirTemp("", "ark-samples-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	for _, it := range items {
		if it.Speech == nil || it.Speech.Task != "tts" {
			continue
		}
		if _, ok := e.findModel("tts", it.ID); !ok {
			return fmt.Errorf("%s is not installed in this library", it.ID)
		}
		for _, v := range it.Speech.Voices {
			text := sampleText(v.Lang)
			if text == "" {
				return fmt.Errorf("no sample text for %s (%s)", v.Lang, it.ID)
			}
			wav, err := e.Speak(ctx, it.ID+":"+strconv.Itoa(v.SID), text, 1)
			if err != nil {
				return fmt.Errorf("%s voice %d: %w", it.ID, v.SID, err)
			}
			name := fmt.Sprintf("%s-%d.m4a", it.ID, v.SID)
			src := filepath.Join(tmp, "voice.wav")
			if err := os.WriteFile(src, wav, 0o644); err != nil {
				return err
			}
			if err := afconvert(src, filepath.Join(dir, name), "-f", "m4af", "-d", "aac", "-b", "40000"); err != nil {
				return err
			}
			out.Voices[it.ID] = append(out.Voices[it.ID], VoiceSample{SID: v.SID, File: name})
		}
	}
	for _, it := range items {
		if it.Speech == nil || it.Speech.Task != "stt" {
			continue
		}
		for _, c := range SampleClips {
			// Transcribe what people will hear: the compressed clip.
			wavPath := filepath.Join(tmp, "clip.wav")
			if err := afconvert(filepath.Join(dir, c.File), wavPath, "-f", "WAVE", "-d", "LEI16@16000", "-c", "1"); err != nil {
				return err
			}
			wav, err := os.ReadFile(wavPath)
			if err != nil {
				return err
			}
			start := time.Now()
			text, err := e.Transcribe(ctx, it.ID, wav)
			if err != nil {
				return fmt.Errorf("%s: %w", it.ID, err)
			}
			secs := float64(time.Since(start).Milliseconds()) / 1000
			out.Wrote[it.ID] = append(out.Wrote[it.ID], Dictated{Text: text, Seconds: secs})
		}
	}
	for id := range out.Voices {
		sort.Slice(out.Voices[id], func(i, j int) bool { return out.Voices[id][i].SID < out.Voices[id][j].SID })
	}
	b, err := json.MarshalIndent(out, "", " ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "samples.json"), append(b, '\n'), 0o644)
}

func afconvert(in, out string, args ...string) error {
	b, err := exec.Command("afconvert", append(args, in, out)...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("afconvert %s: %v %s", filepath.Base(in), err, b)
	}
	return nil
}
