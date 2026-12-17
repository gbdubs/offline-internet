package server

import (
	"encoding/json"
	"net/http"

	"github.com/gbdubs/offline-internet/internal/radio"
)

func (s *Server) apiRadio(w http.ResponseWriter, r *http.Request) (any, error) {
	return map[string]json.RawMessage{
		"sources": radio.Sources, "stations": radio.Stations, "repeaters": radio.Repeaters, "formats": radio.Formats,
	}, nil
}
