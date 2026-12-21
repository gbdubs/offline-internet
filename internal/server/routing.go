package server

import (
	"context"
	"errors"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gbdubs/offline-internet/internal/findex"
	"github.com/gbdubs/offline-internet/internal/routing"
	"github.com/gbdubs/offline-internet/internal/sysinfo"
)

func (s *Server) apiCoverage(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		Action, Preset string
		IDs, Selection []string
		Budget         int64
		Confirm        bool
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	dir := s.Lib.Path("routing")
	if req.Action != "" {
		if !s.coverageMu.TryLock() {
			return nil, errors.New("another routing update is running")
		}
		defer s.coverageMu.Unlock()
	}
	active, err := routing.Installed(dir)
	if err != nil {
		return nil, err
	}
	switch req.Action {
	case "refresh":
		netCtx, stop, err := s.internetContext(r.Context())
		if err != nil {
			return nil, err
		}
		defer stop()
		ctx, cancel := context.WithTimeout(netCtx, 30*time.Second)
		defer cancel()
		if err := routing.Refresh(ctx, dir); err != nil {
			return nil, err
		}
	case "clear":
		if !req.Confirm {
			return nil, errors.New("confirm cleanup of unused routing files")
		}
		s.routeMu.Lock()
		defer s.routeMu.Unlock()
		_, err := routing.Retained(dir, active, true)
		s.Lib.ReclaimSpace()
		return true, err
	case "remove":
		if !req.Confirm {
			return nil, errors.New("confirm routing data removal")
		}
		s.routeMu.Lock()
		defer s.routeMu.Unlock()
		err := routing.Remove(dir, active, req.IDs)
		s.Lib.ReclaimSpace()
		return true, err
	case "", "install":
	default:
		return nil, errors.New("unknown coverage action")
	}
	tiles, err := routing.Available(dir)
	if err != nil {
		return nil, err
	}
	// Keep installed layers selectable for inspection and removal even
	// when the publisher's inbox or a directory entry is gone.
	listed := make(map[string]bool, len(tiles))
	for _, t := range tiles {
		listed[t.ID] = true
	}
	for _, t := range active {
		if !listed[t.ID] {
			tiles = append(tiles, t)
		}
	}
	plan, err := routing.Quote(dir, active, tiles, req.IDs)
	if err != nil {
		return nil, err
	}
	disk, err := s.Lib.Disk()
	if err != nil {
		return nil, err
	}
	space := s.downloadSpace(disk.Free)
	pending := space["pending"].([]string)
	free := space["available"].(int64)
	cat := s.catalog()
	var reserve []string
	chosen := append(slices.Clone(req.Selection), pending...)
	for _, item := range s.Lib.List() {
		chosen = append(chosen, item.ID)
	}
	for _, id := range req.Selection {
		if s.Lib.Get(id) == nil && !slices.Contains(pending, id) {
			reserve = append(reserve, id)
		}
	}
	free = max(0, free-cat.TotalSize(reserve))
	limit := int64(math.MaxInt64)
	if req.Preset != "" {
		p := cat.Preset(req.Preset)
		if p == nil {
			return nil, errors.New("unknown preset")
		}
		p = cat.PresetForRAM(p, int(sysinfo.MemoryBytes()>>30), chosen)
		limit = max(0, p.Budget-cat.PresetSize(append(chosen, p.Items...)))
	}
	if req.Action == "install" {
		ctx := r.Context()
		if slices.ContainsFunc(plan.Pending, func(t routing.Tile) bool { return t.Layer == "rd5" }) {
			var cancel context.CancelFunc
			ctx, cancel, err = s.internetContext(ctx)
			if err != nil {
				return nil, err
			}
			defer cancel()
		}
		var overhead int64
		block := s.driveMedia().AllocationBlockSize
		for _, tile := range plan.Pending {
			overhead += allocationOverhead(tile.Size, block)
		}
		if !plan.Fits(free-overhead, min(limit, req.Budget)) {
			return nil, errors.New("routing update exceeds your budget or available disk space")
		}
		s.routingReserve.Store(plan.Download + overhead)
		defer s.routingReserve.Store(0)
		return true, plan.Install(ctx, dir, active)
	}
	var layers []map[string]any
	for _, it := range cat.Items {
		if it.Category == "maps" {
			layers = append(layers, map[string]any{"title": it.Title, "installed": s.Lib.Get(it.ID) != nil, "size": it.Size})
		}
	}
	return map[string]any{"layers": layers, "tiles": tiles, "active": active, "providers": routing.Providers, "limit": limit, "free": free, "plan": plan}, nil
}
func (s *Server) packPins(ctx context.Context, q string, opt findex.MapOptions, resp *findex.MapResponse) {
	if resp.DrinkingWater != "" || len(resp.Pins) > 0 && resp.Pins[0].Kind == "coordinates" {
		return
	}
	dir := s.Lib.Path("routing")
	active, _ := routing.Installed(dir)
	ctx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer cancel()
	if opt.SearchCenter() != nil {
		for _, suffix := range []string{" near me", " around me", " near here", " around here"} {
			if strings.HasSuffix(strings.ToLower(q), suffix) {
				q = strings.TrimSpace(q[:len(q)-len(suffix)])
				break
			}
		}
	}
	places, _ := routing.MapPlaces(ctx, dir, active, q, opt.SearchCenter(), opt.Limit)
	if len(places) == 0 {
		return
	}
	var pins []findex.MapPin
	for _, p := range places[:min(len(places), 5000)] {
		pin := findex.MapPin{Title: p.Name, Kind: "place", Type: p.Kind, Near: p.Source, Source: p.Source, Lat: p.Point[0], Lon: p.Point[1], Zoom: 17}
		if p.MatchesKind(q) {
			pin.Kind = "feature"
			if pin.Title == "" {
				pin.Title = p.Kind
			}
		}
		pin.SetMapLink(opt.Book)
		pins = append(pins, pin)
	}
	resp.MergePackPins(q, opt, pins)
}
func positions(raw string) ([]routing.Point, error) {
	var stops []routing.Point
	if raw == "" {
		return nil, nil
	}
	for _, p := range strings.Split(raw, ";") {
		a, b, ok := strings.Cut(p, ",")
		lat, e1 := strconv.ParseFloat(a, 64)
		lon, e2 := strconv.ParseFloat(b, 64)
		if !ok || e1 != nil || e2 != nil || math.IsNaN(lat) || math.IsNaN(lon) || math.Abs(lat) > 85 || math.Abs(lon) > 180 {
			return nil, errors.New("those map positions aren't valid")
		}
		stops = append(stops, routing.Point{lat, lon})
	}
	return stops, nil
}
func (s *Server) offlineRoute(r *http.Request, v url.Values) (any, error) {
	stops, err := positions(v.Get("points"))
	if err != nil {
		return nil, err
	}
	q := strings.TrimSpace(v.Get("along"))
	dir := s.Lib.Path("routing")
	if v.Get("live") == "1" {
		if len(stops) < 2 || len(stops) > 200 || len(q) < 2 || len(q) > 256 {
			return nil, errors.New("enter a place or category and a route with 2 to 200 points")
		}
		ctx, cancel := context.WithTimeout(r.Context(), 1500*time.Millisecond)
		defer cancel()
		active, err := routing.Installed(dir)
		if err != nil {
			return nil, err
		}
		return routing.PreviewAlong(ctx, dir, active, stops, s.routePlaces(ctx, stops), q)
	}
	approach, err := positions(v.Get("approach"))
	if err != nil {
		return nil, err
	}
	priority := v.Get("priority")
	if priority != "" && priority != "short" && priority != "fast" {
		return nil, errors.New("unknown route priority")
	}
	o := routing.Options{Mode: v.Get("mode"), Priority: priority, Provider: v.Get("provider"), Stops: stops, Approach: approach, Avoid: map[string]bool{}, Alternatives: v.Get("alternatives") == "1"}
	for _, k := range strings.Split(v.Get("avoid"), ",") {
		if k != "" {
			o.Avoid[k] = true
		}
	}
	if depart := v.Get("departure"); depart != "" {
		o.Departure, err = time.Parse(time.RFC3339, depart)
		if err != nil {
			return nil, err
		}
	}
	return s.planRoute(r.Context(), person(r), o, v)
}

func (s *Server) planRoute(parent context.Context, p *personal, o routing.Options, v url.Values) (any, error) {
	dir, q := s.Lib.Path("routing"), strings.TrimSpace(v.Get("along"))
	stops := o.Stops
	closed := mapClosures(p.saved)
	for _, c := range closed {
		o.Closed = append(o.Closed, routing.Closure{Center: routing.Point{c.Lat, c.Lon}, Radius: c.Meters})
	}
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	active, err := routing.Installed(dir)
	if err != nil {
		return nil, err
	}
	if len(q) > 0 && len(q) < 2 {
		return nil, errors.New("enter a place or category")
	}
	var fallback error
	if o.Provider != "zim" && len(active) > 0 {
		s.routeMu.Lock()
		defer s.routeMu.Unlock()
		canEstimate := o.Provider == "" && v.Get("book") != "" && supportsStreetEstimate(o)
		detail := ctx
		if canEstimate {
			// Leave time for a whole-trip street map estimate on dense trips.
			var stop context.CancelFunc
			detail, stop = context.WithTimeout(ctx, 10*time.Second)
			defer stop()
		}
		graph, trip, e := routing.Load(detail, dir, active, o)
		if e == nil {
			if q == "" {
				return trip, nil
			}
			if v.Get("alternative") == "1" {
				if len(trip.Alternatives) == 0 {
					return nil, errors.New("the selected alternative is no longer available, recalculate the route")
				}
				trip = trip.Alternatives[0]
			}
			places, err := routing.Places(ctx, dir, active, q, nil, graph)
			if err != nil {
				return nil, err
			}
			return routing.Along(ctx, graph, trip, o, append(places, s.routePlaces(ctx, trip.Points)...), q), nil
		}
		if !canEstimate || ctx.Err() != nil {
			return nil, e
		}
		if routing.Unconnected(e) {
			if len(closed) > 0 || q != "" {
				return nil, e
			}
		} else if !errors.Is(e, routing.ErrMissing) && !routing.ExceedsDetail(e) && !errors.Is(e, context.DeadlineExceeded) {
			return nil, e
		}
		fallback = e
	}
	if v.Get("book") == "" {
		return nil, routing.ErrMissing
	}
	if o.Provider != "" && o.Provider != "zim" || !supportsStreetEstimate(o) {
		return nil, errors.New("no compatible network for this mode, approach or avoidance")
	}
	result, err := s.Find.RouteWithPriority(ctx, v.Get("book"), o.Mode, stops, closed, o.Priority)
	if err != nil {
		if fallback != nil && ctx.Err() == nil {
			return nil, fallback
		}
		return nil, err
	}
	if fallback != nil {
		if len(result.Gaps) == len(result.Segments) {
			return nil, fallback
		}
		markStreetEstimate(result, fallback)
	}
	if q != "" {
		trip := &routing.Result{}
		for _, seg := range result.Segments {
			trip.Segments = append(trip.Segments, routing.Segment{Points: seg.Points})
		}
		places, _ := routing.Places(ctx, dir, active, q, nil, nil)
		return routing.Along(ctx, nil, trip, o, append(places, s.routePlaces(ctx, result.Points)...), q), nil
	}
	return result, nil
}

func supportsStreetEstimate(o routing.Options) bool {
	return o.Mode != "bike" && len(o.Avoid) == 0 && len(o.Approach) == 0
}

// Never turn a failed access check into navigable directions by switching
// to drawing tiles. Carry the warning through both the summary and each leg.
func markStreetEstimate(result *findex.RouteResult, cause error) {
	warning := "Trip exceeds detailed routing limits. Using a street map estimate."
	previewOnly := routing.Unconnected(cause)
	if previewOnly {
		warning = "The routing pack found no accessible connection. This street map estimate is for planning only."
		result.Guidance = "none"
	} else if errors.Is(cause, routing.ErrMissing) {
		warning = "No single installed network covers these stops and mode. Using a street map estimate."
	}
	result.Warnings = append(result.Warnings, warning)
	for _, seg := range result.Segments {
		seg.Warnings = result.Warnings
		if previewOnly {
			seg.Guidance = "none"
		}
	}
}

func (s *Server) routePlaces(ctx context.Context, path []routing.Point) []routing.Place {
	var out []routing.Place
	cells := map[[2]int]bool{}
	for _, p := range path {
		if ctx.Err() != nil {
			break
		}
		cell := [2]int{int(math.Floor(p[0] * 20)), int(math.Floor(p[1] * 20))}
		if cells[cell] {
			continue
		}
		cells[cell] = true
		for _, v := range s.Find.PlacesIn(p[0]-.08, p[1]-.12, p[0]+.08, p[1]+.12, 18, 1500) {
			out = append(out, routing.Place{Name: v.Name, Kind: v.Type, Point: routing.Point{v.Lat, v.Lon}, Source: v.Source + " • date unknown"})
		}
		if len(cells) >= 50 {
			break
		}
	}
	return out
}
