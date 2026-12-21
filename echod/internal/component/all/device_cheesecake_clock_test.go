//go:build cheesecake

package all

func init() {
	deviceSpecific = append(deviceSpecific,
		"clock_24_hour",
		"clock_actual_brightness",
		"clock_ambient_light",
		"clock_auto_brightness_max",
		"clock_auto_brightness_min",
		"clock_display",
		"clock_display_auto_brightness",
		"clock_display_brightness",
		"clock_display_text",
		"clock_night_brightness",
		"clock_night_mode",
	)
}
