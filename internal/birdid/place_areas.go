package birdid

// The areas LiferList has place tables for: the United States, Canada, Mexico
// and the United Kingdom, each with its top-level states, provinces or nations.
//
// Where this list comes from: LiferList's `scripts/lib/region-months/cli.ts`
// (DEFAULT_COUNTRIES = US, CA, MX, GB, "the countries that have a table at
// first") and, for the states, the entries of its bundled region data
// (`packages/shared/src/regions/data.ts`, Unicode CLDR 48.2 adjusted to eBird's
// codes) that have no parent subdivision: the same filter
// `scripts/lib/region-months/states.ts` (matchStates) uses. That is 51 + 13 +
// 32 + 4 = 100 states plus the 4 countries: 104 areas. A state LiferList has no
// rows for still answers (its state tables are null), so the list is the set of
// areas to ask for, not a promise that each one has data.

// CoveredState is one state, province or nation of a covered country.
type CoveredState struct {
	Code string // ISO 3166-2, "US-OK"
	Name string // English, for a settings screen
}

// CoveredCountry is a country with place tables and its states.
type CoveredCountry struct {
	Code   string // ISO 3166-1 alpha-2, "US"
	Name   string
	States []CoveredState
}

// CoveredCountries is every country with place tables, in the order LiferList
// lists them.
var CoveredCountries = []CoveredCountry{
	{Code: "US", Name: "United States", States: []CoveredState{
		{"US-AL", "Alabama"},
		{"US-AK", "Alaska"},
		{"US-AZ", "Arizona"},
		{"US-AR", "Arkansas"},
		{"US-CA", "California"},
		{"US-CO", "Colorado"},
		{"US-CT", "Connecticut"},
		{"US-DE", "Delaware"},
		{"US-FL", "Florida"},
		{"US-GA", "Georgia"},
		{"US-HI", "Hawaii"},
		{"US-ID", "Idaho"},
		{"US-IL", "Illinois"},
		{"US-IN", "Indiana"},
		{"US-IA", "Iowa"},
		{"US-KS", "Kansas"},
		{"US-KY", "Kentucky"},
		{"US-LA", "Louisiana"},
		{"US-ME", "Maine"},
		{"US-MD", "Maryland"},
		{"US-MA", "Massachusetts"},
		{"US-MI", "Michigan"},
		{"US-MN", "Minnesota"},
		{"US-MS", "Mississippi"},
		{"US-MO", "Missouri"},
		{"US-MT", "Montana"},
		{"US-NE", "Nebraska"},
		{"US-NV", "Nevada"},
		{"US-NH", "New Hampshire"},
		{"US-NJ", "New Jersey"},
		{"US-NM", "New Mexico"},
		{"US-NY", "New York"},
		{"US-NC", "North Carolina"},
		{"US-ND", "North Dakota"},
		{"US-OH", "Ohio"},
		{"US-OK", "Oklahoma"},
		{"US-OR", "Oregon"},
		{"US-PA", "Pennsylvania"},
		{"US-RI", "Rhode Island"},
		{"US-SC", "South Carolina"},
		{"US-SD", "South Dakota"},
		{"US-TN", "Tennessee"},
		{"US-TX", "Texas"},
		{"US-UT", "Utah"},
		{"US-VT", "Vermont"},
		{"US-VA", "Virginia"},
		{"US-WA", "Washington"},
		{"US-DC", "Washington DC"},
		{"US-WV", "West Virginia"},
		{"US-WI", "Wisconsin"},
		{"US-WY", "Wyoming"},
	}},
	{Code: "CA", Name: "Canada", States: []CoveredState{
		{"CA-AB", "Alberta"},
		{"CA-BC", "British Columbia"},
		{"CA-MB", "Manitoba"},
		{"CA-NB", "New Brunswick"},
		{"CA-NL", "Newfoundland and Labrador"},
		{"CA-NT", "Northwest Territories"},
		{"CA-NS", "Nova Scotia"},
		{"CA-NU", "Nunavut"},
		{"CA-ON", "Ontario"},
		{"CA-PE", "Prince Edward Island"},
		{"CA-QC", "Quebec"},
		{"CA-SK", "Saskatchewan"},
		{"CA-YT", "Yukon"},
	}},
	{Code: "MX", Name: "Mexico", States: []CoveredState{
		{"MX-AGU", "Aguascalientes"},
		{"MX-BCN", "Baja California"},
		{"MX-BCS", "Baja California Sur"},
		{"MX-CAM", "Campeche"},
		{"MX-CHP", "Chiapas"},
		{"MX-CHH", "Chihuahua"},
		{"MX-CMX", "Ciudad de Mexico"},
		{"MX-COA", "Coahuila"},
		{"MX-COL", "Colima"},
		{"MX-DUR", "Durango"},
		{"MX-GUA", "Guanajuato"},
		{"MX-GRO", "Guerrero"},
		{"MX-HID", "Hidalgo"},
		{"MX-JAL", "Jalisco"},
		{"MX-MEX", "Mexico State"},
		{"MX-MIC", "Michoacán"},
		{"MX-MOR", "Morelos"},
		{"MX-NAY", "Nayarit"},
		{"MX-NLE", "Nuevo León"},
		{"MX-OAX", "Oaxaca"},
		{"MX-PUE", "Puebla"},
		{"MX-QUE", "Querétaro"},
		{"MX-ROO", "Quintana Roo"},
		{"MX-SLP", "San Luis Potosí"},
		{"MX-SIN", "Sinaloa"},
		{"MX-SON", "Sonora"},
		{"MX-TAB", "Tabasco"},
		{"MX-TAM", "Tamaulipas"},
		{"MX-TLA", "Tlaxcala"},
		{"MX-VER", "Veracruz"},
		{"MX-YUC", "Yucatán"},
		{"MX-ZAC", "Zacatecas"},
	}},
	{Code: "GB", Name: "United Kingdom", States: []CoveredState{
		{"GB-ENG", "England"},
		{"GB-NIR", "Northern Ireland"},
		{"GB-SCT", "Scotland"},
		{"GB-WLS", "Wales"},
	}},
}

// CoveredPlace is one answer's place: a country alone (State "") or a state.
type CoveredPlace struct {
	Country string
	State   string
}

// CoveredPlaces lists every covered area, each country first, then its states.
func CoveredPlaces() []CoveredPlace {
	var out []CoveredPlace
	for _, c := range CoveredCountries {
		out = append(out, CoveredPlace{Country: c.Code})
		for _, s := range c.States {
			out = append(out, CoveredPlace{Country: c.Code, State: s.Code})
		}
	}
	return out
}
