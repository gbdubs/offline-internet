package server

import (
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"

	"github.com/gbdubs/offline-internet/internal/library"
	"github.com/gbdubs/offline-internet/internal/speech"
)

// Voice samples (web/samples) are AAC in MP4; the system's own table may name
// a type that some browsers won't play.
func init() { mime.AddExtensionType(".m4a", "audio/mp4") }

func (s *Server) apiSpeech(w http.ResponseWriter, r *http.Request) (any, error) {
	return s.Speech.Status(), nil
}

func (s *Server) apiSpeechSettings(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		Voice     *string  `json:"voice"`
		Rate      *float64 `json:"rate"`
		Dictation *string  `json:"dictation"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if req.Rate != nil && (*req.Rate < 0.5 || *req.Rate > 2) {
		return nil, errors.New("the reading speed must be between 0.5 and 2")
	}
	if err := s.Lib.UpdateSettings(func(st *library.Settings) {
		if req.Voice != nil {
			st.Voice = *req.Voice
		}
		if req.Rate != nil {
			st.SpeechRate = *req.Rate
		}
		if req.Dictation != nil {
			st.Dictation = *req.Dictation
		}
	}); err != nil {
		return nil, err
	}
	return s.Speech.Status(), nil
}

// apiSpeechSay reads text aloud and answers with a WAV file.
func (s *Server) apiSpeechSay(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Text  string  `json:"text"`
		Voice string  `json:"voice"`
		Rate  float64 `json:"rate"`
	}
	if err := decode(r, &req); err != nil {
		writeJSON(w, 400, map[string]string{"error": err.Error()})
		return
	}
	wav, err := s.Speech.Speak(r.Context(), req.Voice, req.Text, req.Rate)
	if err != nil {
		writeJSON(w, 400, map[string]string{"error": err.Error()})
		return
	}
	w.Header().Set("Content-Type", "audio/wav")
	w.Header().Set("Content-Length", strconv.Itoa(len(wav)))
	w.Header().Set("Cache-Control", "no-store")
	w.Write(wav)
}

// apiSpeechTranscribe turns a WAV recording (the request body) into text.
func (s *Server) apiSpeechTranscribe(w http.ResponseWriter, r *http.Request) (any, error) {
	wav, err := io.ReadAll(http.MaxBytesReader(w, r.Body, speech.MaxAudio+1))
	if err != nil {
		return nil, errors.New("the recording is too long; record less at a time")
	}
	text, err := s.Speech.Transcribe(r.Context(), r.URL.Query().Get("model"), wav)
	if err != nil {
		return nil, err
	}
	return map[string]string{"text": text}, nil
}
