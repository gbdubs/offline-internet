package places

const (
	PublicSpringsSet   = "places-public-springs"
	PublicSpringsTitle = "Public springs"
	PublicSpring       = "Public spring"
	HistoricSpring     = "Historic spring"
)

// These are documented outlets and spring sites. See catalog/places/public-springs.md
// for coordinates, sources and attribution.
func publicSprings(_ *distiller) ([]Point, error) {
	public := func(name string, lat, lon float64, note string) Point {
		return Point{Name: name, Lat: lat, Lon: lon, Type: PublicSpring,
			Water: &WaterDetails{Access: "public", Note: note}}
	}
	const (
		manitou  = "Mineral spring outlet on the Manitou Springs walking tour."
		saratoga = "Mineral spring site in Saratoga Spa State Park. Follow posted guidance."
		roadside = "Roadside spring sampled by the Mountain Watershed Association. Water quality varies."
	)
	return []Point{
		public("Ward Spring", 40.0681953, -105.5042061, "Roadside outlet on Utica Street near Ward, Colorado."),
		{Name: "Matrimony Spring", Lat: 38.6029657, Lon: -109.5716548, Type: HistoricSpring,
			Water: &WaterDetails{Access: "historical", Note: "Grand County closed the public outlet after contamination. Check locally for current conditions."}},
		public("Cheyenne Spring", 38.8590056, -104.9183200, manitou),
		public("Iron Spring", 38.8567635, -104.9282339, manitou),
		public("Navajo Spring", 38.8589302, -104.9179866, manitou),
		public("Seven Minute Spring", 38.8586632, -104.9117070, manitou),
		public("Shoshone Spring", 38.8581526, -104.9172767, manitou),
		public("Stratton Spring", 38.8590187, -104.9194879, manitou),
		public("Twin Spring", 38.8585068, -104.9213336, manitou),
		public("Wheeler Spring", 38.8596119, -104.9182613, manitou),
		public("Hayes Spring", 43.0513159, -73.8054823, saratoga),
		public("Island Spouter", 43.0516496, -73.8055533, saratoga),
		public("Karista Spring", 43.0499645, -73.8050727, saratoga),
		public("Orenda Spring", 43.0537779, -73.8070547, saratoga),
		public("Polaris Spring", 43.0507729, -73.8040258, saratoga),
		public("State Seal Spring", 43.0579388, -73.8038589, saratoga),
		public("State Seal Spring", 43.0508925, -73.8045435, saratoga),
		public("Tallulah Spring", 43.0504622, -73.8034235, saratoga),
		public("Beck Springs", 40.050241, -79.263893, roadside),
		public("Blue Hole Spring", 39.972525, -79.298164, roadside),
		public("Ore Mines Drill Spring", 40.094700, -79.514497, roadside),
		public("Summit Spring", 39.859723, -79.662013, roadside),
	}, nil
}
