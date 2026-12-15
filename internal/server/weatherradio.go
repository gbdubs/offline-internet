package server

import (
	"encoding/json"
	"net/http"

	"github.com/gbdubs/offline-internet/internal/weatherradio"
)

func (s *Server) apiWeatherRadio(w http.ResponseWriter, r *http.Request) (any, error) {
	return json.RawMessage(weatherradio.Snapshot), nil
}
