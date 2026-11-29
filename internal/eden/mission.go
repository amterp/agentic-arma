package eden

// The section and names of the mission attributes that hold a mission's
// date, time of day and weather, as the editor's commands take them.
const (
	Intel = "Intel"

	IntelDate             = "IntelDate"
	IntelTimeH            = "IntelTime"
	IntelOvercast         = "IntelWeatherStart"
	IntelOvercastForecast = "IntelWeatherForecast"
	IntelFog              = "IntelFogStart"
	IntelFogForecast      = "IntelFogForecast"
	IntelRainForced       = "IntelRainIsForced"
	IntelRain             = "IntelRainStart"
	IntelRainForecast     = "IntelRainForecast"
	IntelForecastAfterS   = "IntelTimeOfChanges"
)

// IntelNames lists them in the order a reader wants them.
var IntelNames = []string{IntelDate, IntelTimeH, IntelOvercast, IntelOvercastForecast, IntelFog, IntelFogForecast,
	IntelRainForced, IntelRain, IntelRainForecast, IntelForecastAfterS}
