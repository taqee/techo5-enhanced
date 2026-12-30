//go:build cheesecake

// Package clockmatrix drives the Echo Dot with Clock (5th gen, cheesecake) 5x21 LED dot matrix
// plus its Timer (LED 105) and Alarm (LED 106) indicators via the kernel's led_class_frame sysfs
// interface (/sys/class/leds/*:frame_{0,1,2}), supporting AW21036, LP5036 and IS31FL3246 variants.
//
// By default it displays the live local clock (HH:MM) with ambient-light auto-brightness and
// hardware timer/alarm indicator dots. Home Assistant can also control the display via native
// ESPHome entities (on/off, auto-brightness, manual brightness, persistent text) and actions
// (display_text with optional duration in seconds, display_clear).
package clockmatrix

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	esphome "github.com/ygelfand/go-esphome-device"

	"github.com/HuskerMinion/techo5/echod/internal/component"
	"github.com/HuskerMinion/techo5/echod/internal/config"
	"github.com/HuskerMinion/techo5/echod/internal/feature/busy"
	"github.com/HuskerMinion/techo5/echod/internal/feature/media"
	"github.com/HuskerMinion/techo5/echod/internal/hardware/speaker"
	"github.com/HuskerMinion/techo5/echod/internal/layout"
)

const (
	matrixCols  = 21
	matrixRows  = 5
	ambientGlob = "/sys/bus/iio/devices/iio:device*/in_intensity0_raw"
)

type savedState struct {
	MinBrt    int  `json:"min_brightness"`
	MaxBrt    int  `json:"max_brightness"`
	NightBrt  int  `json:"night_brightness"`
	NightMode bool `json:"night_mode"`
	Clock24   bool `json:"clock_24h"`

	Enabled    bool   `json:"enabled"`
	AutoBrt    bool   `json:"auto_brightness"`
	ManualBrt  int    `json:"brightness"`
	StaticText string `json:"text,omitempty"`
}

func statePath() string {
	return filepath.Join(layout.StateDir, "clockmatrix.json")
}

func init() {
	component.Register(component.Device, Get(), component.Order(88))
}

var (
	once   sync.Once
	shared *Matrix
)

func Get() *Matrix {
	once.Do(func() { shared = newMatrix() })
	return shared
}

type Matrix struct {
	minBrt    int
	maxBrt    int
	nightBrt  int
	nightMode bool
	clock24   bool

	numMin    *esphome.Number
	numMax    *esphome.Number
	numNight  *esphome.Number
	swNight   *esphome.Switch
	swClock24 *esphome.Switch

	mu sync.Mutex

	enabled    bool
	autoBrt    bool
	manualBrt  int
	staticText string
	tempText   string
	tempUntil  time.Time
	scrollPos  int
	lastText   string

	ambientSensor    *esphome.Sensor
	brightnessSensor *esphome.Sensor
	swEnabled        *esphome.Switch
	swAutoBrt        *esphome.Switch
	numBrt           *esphome.Number
	txtText          *esphome.Text
	actions          []*esphome.Action
	notifyCh         chan struct{}
}

func newMatrix() *Matrix {
	m := &Matrix{
		minBrt:   4,
		maxBrt:   255,
		nightBrt: 4,

		enabled:   true,
		autoBrt:   true,
		manualBrt: 120,
		notifyCh:  make(chan struct{}, 1),
	}
	m.loadState()

	m.numMin = &esphome.Number{
		Base: esphome.Base{
			ObjectID: "clock_auto_brightness_min",
			Name:     "Clock auto brightness min",
			Icon:     "mdi:brightness-4",
			Category: esphome.CategoryConfig,
		},
		Min: 1, Max: 255, Step: 1,
		Mode: esphome.NumberSlider,
		OnCommand: func(v float32) {
			m.mu.Lock()
			m.minBrt = int(math.Max(1, math.Min(float64(m.maxBrt), math.Round(float64(v)))))
			b := m.minBrt
			m.saveLocked()
			m.mu.Unlock()
			m.numMin.Set(float32(b))
			m.wake()
		},
	}
	m.numMin.Set(float32(m.minBrt))

	m.numMax = &esphome.Number{
		Base: esphome.Base{
			ObjectID: "clock_auto_brightness_max",
			Name:     "Clock auto brightness max",
			Icon:     "mdi:brightness-7",
			Category: esphome.CategoryConfig,
		},
		Min: 1, Max: 255, Step: 1,
		Mode: esphome.NumberSlider,
		OnCommand: func(v float32) {
			m.mu.Lock()
			m.maxBrt = int(math.Max(float64(m.minBrt), math.Min(255, math.Round(float64(v)))))
			b := m.maxBrt
			m.saveLocked()
			m.mu.Unlock()
			m.numMax.Set(float32(b))
			m.wake()
		},
	}
	m.numMax.Set(float32(m.maxBrt))

	m.numNight = &esphome.Number{
		Base: esphome.Base{
			ObjectID: "clock_night_brightness",
			Name:     "Clock night brightness",
			Icon:     "mdi:brightness-3",
			Category: esphome.CategoryConfig,
		},
		Min: 1, Max: 30, Step: 1,
		Mode: esphome.NumberSlider,
		OnCommand: func(v float32) {
			b := int(math.Max(1, math.Min(30, math.Round(float64(v)))))
			m.mu.Lock()
			m.nightBrt = b
			m.saveLocked()
			m.mu.Unlock()
			m.numNight.Set(float32(b))
			m.wake()
		},
	}
	m.numNight.Set(float32(m.nightBrt))

	m.swNight = &esphome.Switch{
		Base: esphome.Base{
			ObjectID: "clock_night_mode",
			Name:     "Clock night mode",
			Icon:     "mdi:weather-night",
			Category: esphome.CategoryConfig,
		},
		OnCommand: func(v bool) {
			m.mu.Lock()
			m.nightMode = v
			m.saveLocked()
			m.mu.Unlock()
			m.swNight.Set(v)
			m.wake()
		},
	}
	m.swNight.Set(m.nightMode)

	m.swClock24 = &esphome.Switch{
		Base: esphome.Base{
			ObjectID: "clock_24_hour",
			Name:     "Clock 24-hour format",
			Icon:     "mdi:clock-outline",
			Category: esphome.CategoryConfig,
		},
		OnCommand: func(v bool) {
			m.mu.Lock()
			m.clock24 = v
			m.saveLocked()
			m.mu.Unlock()
			m.swClock24.Set(v)
			m.wake()
		},
	}
	m.swClock24.Set(m.clock24)

	m.ambientSensor = &esphome.Sensor{
		Base: esphome.Base{
			ObjectID: "clock_ambient_light",
			Name:     "Clock ambient light",
			Icon:     "mdi:brightness-5",
		},
		Decimals:   2,
		StateClass: esphome.StateClassMeasurement,
	}

	m.brightnessSensor = &esphome.Sensor{
		Base: esphome.Base{
			ObjectID: "clock_actual_brightness",
			Name:     "Clock actual brightness",
			Icon:     "mdi:brightness-6",
		},
		Unit:       "%",
		Decimals:   1,
		StateClass: esphome.StateClassMeasurement,
	}

	m.swEnabled = &esphome.Switch{
		Base: esphome.Base{
			ObjectID: "clock_display",
			Name:     "Clock display",
			Icon:     "mdi:clock-digital",
			Category: esphome.CategoryConfig,
		},
		OnCommand: func(v bool) {
			m.mu.Lock()
			m.enabled = v
			m.saveLocked()
			m.mu.Unlock()
			m.swEnabled.Set(v)
			m.wake()
		},
	}
	m.swEnabled.Set(m.enabled)

	m.swAutoBrt = &esphome.Switch{
		Base: esphome.Base{
			ObjectID: "clock_display_auto_brightness",
			Name:     "Clock display auto brightness",
			Icon:     "mdi:brightness-auto",
			Category: esphome.CategoryConfig,
		},
		OnCommand: func(v bool) {
			m.mu.Lock()
			m.autoBrt = v
			m.saveLocked()
			m.mu.Unlock()
			m.swAutoBrt.Set(v)
			m.wake()
		},
	}
	m.swAutoBrt.Set(m.autoBrt)

	m.numBrt = &esphome.Number{
		Base: esphome.Base{
			ObjectID: "clock_display_brightness",
			Name:     "Clock display brightness",
			Icon:     "mdi:brightness-6",
			Category: esphome.CategoryConfig,
		},
		Min:  1,
		Max:  255,
		Step: 1,
		Mode: esphome.NumberSlider,
		OnCommand: func(v float32) {
			b := int(v + 0.5)
			if b < 1 {
				b = 1
			}
			if b > 255 {
				b = 255
			}
			m.mu.Lock()
			m.manualBrt = b
			m.saveLocked()
			m.mu.Unlock()
			m.numBrt.Set(float32(b))
			m.wake()
		},
	}
	m.numBrt.Set(float32(m.manualBrt))

	m.txtText = &esphome.Text{
		Base: esphome.Base{
			ObjectID: "clock_display_text",
			Name:     "Clock display text",
			Icon:     "mdi:message-text-clock",
		},
		MaxLength: 120,
		OnCommand: func(v string) {
			v = strings.TrimSpace(v)
			m.mu.Lock()
			m.staticText = v
			m.tempText = ""
			m.tempUntil = time.Time{}
			m.scrollPos = 0
			m.saveLocked()
			m.mu.Unlock()
			m.txtText.Set(v)
			m.wake()
		},
	}
	m.txtText.Set(m.staticText)

	m.actions = []*esphome.Action{
		{
			Name: "display_text",
			Args: []esphome.Arg{
				{Name: "text", Type: esphome.ArgString},
				{Name: "seconds", Type: esphome.ArgInt},
			},
			Run: func(c esphome.Call) (any, error) {
				txt := strings.TrimSpace(c.String("text"))
				secs := c.Int("seconds")
				m.ShowText(txt, secs)
				return nil, nil
			},
		},
		{
			Name: "display_clear",
			Run: func(c esphome.Call) (any, error) {
				m.Clear()
				return nil, nil
			},
		},
	}

	return m
}

func (m *Matrix) loadState() {
	b, err := os.ReadFile(statePath())
	if err != nil {
		return
	}
	var st savedState
	if err := json.Unmarshal(b, &st); err != nil {
		return
	}
	if st.MinBrt >= 1 && st.MinBrt <= 255 {
		m.minBrt = st.MinBrt
	}
	if st.MaxBrt >= m.minBrt && st.MaxBrt <= 255 {
		m.maxBrt = st.MaxBrt
	}
	if st.NightBrt >= 1 && st.NightBrt <= 30 {
		m.nightBrt = st.NightBrt
	}
	m.nightMode = st.NightMode
	m.clock24 = st.Clock24
	m.enabled = st.Enabled
	m.autoBrt = st.AutoBrt
	if st.ManualBrt >= 1 && st.ManualBrt <= 255 {
		m.manualBrt = st.ManualBrt
	}
	m.staticText = st.StaticText
}

func (m *Matrix) saveLocked() {
	st := savedState{
		MinBrt:    m.minBrt,
		MaxBrt:    m.maxBrt,
		NightBrt:  m.nightBrt,
		NightMode: m.nightMode,
		Clock24:   m.clock24,

		Enabled:    m.enabled,
		AutoBrt:    m.autoBrt,
		ManualBrt:  m.manualBrt,
		StaticText: m.staticText,
	}
	b, err := json.Marshal(st)
	if err != nil {
		return
	}
	p := statePath()
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err == nil {
		_ = os.Rename(tmp, p)
	}
}

func (m *Matrix) Name() string { return "clock matrix" }

func (m *Matrix) Entities() []esphome.Entity {
	return []esphome.Entity{m.swEnabled, m.swAutoBrt, m.numBrt, m.txtText,
		m.ambientSensor, m.brightnessSensor,
		m.numMin, m.numMax, m.numNight, m.swNight, m.swClock24}
}

func (m *Matrix) Actions() []*esphome.Action { return m.actions }

func (m *Matrix) wake() {
	select {
	case m.notifyCh <- struct{}{}:
	default:
	}
}

// ShowText displays txt for secs seconds (secs <= 0 sets persistent text until cleared).
func (m *Matrix) ShowText(txt string, secs int) {
	m.mu.Lock()
	if secs > 0 {
		m.tempText = txt
		m.tempUntil = time.Now().Add(time.Duration(secs) * time.Second)
	} else {
		m.staticText = txt
		m.tempText = ""
		m.tempUntil = time.Time{}
		m.saveLocked()
	}
	m.scrollPos = 0
	m.mu.Unlock()
	if secs <= 0 {
		m.txtText.Set(txt)
	}
	m.wake()
}

// Clear returns the display immediately to the live clock.
func (m *Matrix) Clear() {
	m.mu.Lock()
	m.staticText = ""
	m.tempText = ""
	m.tempUntil = time.Time{}
	m.scrollPos = 0
	m.saveLocked()
	m.mu.Unlock()
	m.txtText.Set("")
	m.wake()
}

func findFrames() ([]string, error) {
	frames := make([]string, 3)
	for i := 0; i < 3; i++ {
		matches, err := filepath.Glob(fmt.Sprintf("/sys/class/leds/*:frame_%d", i))
		if err != nil || len(matches) == 0 {
			return nil, fmt.Errorf("clock matrix: missing /sys/class/leds/*:frame_%d", i)
		}
		frames[i] = matches[0]
	}
	return frames, nil
}

func writeBrightness(frames []string, brt int) error {
	brt = int(math.Max(0, math.Min(255, float64(brt))))
	for _, f := range frames {
		if err := os.WriteFile(
			filepath.Join(f, "brightness"),
			[]byte(strconv.Itoa(brt)), 0644); err != nil {
			return err
		}
	}
	return nil
}

func supportsGlobalCurrent(frames []string) bool {
	for _, f := range frames {
		if !strings.HasPrefix(filepath.Base(f), "aw21036:") {
			return false
		}
		if _, err := os.Stat(filepath.Join(f,
			"device", "global_current")); err != nil {
			return false
		}
	}
	return true
}

func writeGlobalCurrent(frames []string, current int) error {
	for _, f := range frames {
		path := filepath.Join(f, "device", "global_current")
		value := strconv.Itoa(current)
		if err := os.WriteFile(path, []byte(value), 0644); err != nil {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.TrimSpace(string(b)) != value {
			return fmt.Errorf("global current verification failed: %s", f)
		}
	}
	return nil
}

func applyDimming(frames []string, level float64,
	supported bool, current *int) error {

	level = math.Max(0, math.Min(255, level))
	nextCurrent := 255

	if supported {
		if *current == 32 && level <= 26 {
			nextCurrent = 32
		} else if level < 20 {
			nextCurrent = 32
		}
	}

	pwm := int(math.Round(level * 255 / float64(nextCurrent)))

	if supported && nextCurrent != *current {
		// Reduce output before switching current.
		if err := writeBrightness(frames, 0); err != nil {
			return err
		}
		if err := writeGlobalCurrent(frames, nextCurrent); err != nil {
			*current = -1
			return err
		}
		*current = nextCurrent
	}

	return writeBrightness(frames, pwm)
}

func writeGrid(frames []string, grid [matrixCols][matrixRows]uint8, timerOn, alarmOn bool) error {
	var raw [3][36]uint8
	for col := 0; col < matrixCols; col++ {
		for row := 0; row < matrixRows; row++ {
			led := col*5 + row
			slot := led + 1 // slot 0 is unconnected on cheesecake
			raw[slot/36][slot%36] = grid[col][row]
		}
	}
	if timerOn {
		raw[2][34] = 0xff
	}
	if alarmOn {
		raw[2][35] = 0xff
	}
	for i := 0; i < 3; i++ {
		var sb strings.Builder
		sb.Grow(72)
		for _, b := range raw[i] {
			fmt.Fprintf(&sb, "%02x", b)
		}
		if err := os.WriteFile(filepath.Join(frames[i], "frame"), []byte(sb.String()), 0644); err != nil {
			return err
		}
	}
	return nil
}

func readAmbientLight() (float64, error) {
	matches, err := filepath.Glob(ambientGlob)
	if err != nil {
		return 0, err
	}

	for _, path := range matches {
		dir := filepath.Dir(path)
		name, err := os.ReadFile(filepath.Join(dir, "name"))
		if err != nil || strings.TrimSpace(string(name)) != "tsl2540" {
			continue
		}

		read := func(file string) (float64, error) {
			b, err := os.ReadFile(filepath.Join(dir, file))
			if err != nil {
				return 0, err
			}
			return strconv.ParseFloat(strings.TrimSpace(string(b)), 64)
		}

		gain, e1 := read("in_intensity_calibscale")
		integration, e2 := read("in_intensity_integration_time")
		raw, e3 := read("in_intensity0_raw")
		gain2, e4 := read("in_intensity_calibscale")
		integration2, e5 := read("in_intensity_integration_time")

		if e1 != nil || e2 != nil || e3 != nil ||
			e4 != nil || e5 != nil ||
			gain <= 0 || integration <= 0 ||
			gain != gain2 || integration != integration2 {
			return 0, fmt.Errorf("unstable ambient sensor")
		}

		v := raw / (gain * integration)
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return 0, fmt.Errorf("invalid ambient value")
		}

		return math.Max(0, v), nil
	}

	return 0, fmt.Errorf("TSL2540 not found")
}

func ambientTarget(light float64) float64 {
	return math.Max(4, math.Min(255,
		6+20*math.Pow(math.Log10(1+light), 1.5)))
}

// quietLevel is the brightness in quiet hours: never over the night brightness, for a clock beside a
// bed, and left alone when the room or the settings already have it lower.
func quietLevel(level float64, nightBrt int, quiet bool) float64 {
	if quiet {
		return math.Min(level, float64(nightBrt))
	}
	return level
}

func (m *Matrix) Run(ctx context.Context) error {
	frames, err := findFrames()
	if err != nil {
		slog.Info("clock matrix not present; skipping", "err", err)
		<-ctx.Done()
		return nil
	}
	slog.Info("clock matrix ready", "frame0", filepath.Base(frames[0]))

	defer func() {
		var blank [matrixCols][matrixRows]uint8
		_ = writeGrid(frames, blank, false, false)
	}()

	lastBrt := -1
	lastLevel := -1.0
	current := -1
	currentSupported := supportsGlobalCurrent(frames)

	ambientCh := make(chan float64, 1)
	sensorCtx, stopSensor := context.WithCancel(ctx)
	defer stopSensor()

	go func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			if light, err := readAmbientLight(); err == nil {
				select {
				case ambientCh <- light:
				default:
				}
			}
			select {
			case <-sensorCtx.Done():
				return
			case <-ticker.C:
			}
		}
	}()

	targetLog := math.Log(56)
	stage1 := targetLog
	stage2 := targetLog
	lastFilterAt := time.Now()
	filteredBrt := 56.0
	lastScrollAt := time.Time{}

	lastSnapAt := time.Time{}
	var timerOn, alarmOn bool

	// Track speaker volume/mute changes to flash a temporary volume overlay (2.5 s).
	lastVol := media.Get().Volume()
	lastMuted := media.Get().Muted()
	var volUntil time.Time

	tick := time.NewTicker(70 * time.Millisecond)
	defer tick.Stop()

	for {
		now := time.Now()

		select {
		case light := <-ambientCh:
			targetLog = math.Log(ambientTarget(light))
			m.ambientSensor.Set(float32(light))
		default:
		}

		dt := now.Sub(lastFilterAt).Seconds()
		lastFilterAt = now
		alpha := 1 - math.Exp(-dt/0.4)
		stage1 += alpha * (targetLog - stage1)
		stage2 += alpha * (stage1 - stage2)
		filteredBrt = math.Exp(stage2)

		if now.Sub(lastSnapAt) >= time.Second {
			snap := busy.Look(now)
			timerOn = !snap.NextTimer.IsZero()
			alarmOn = !snap.NextAlarm.IsZero()
			lastSnapAt = now
		}

		curVol := media.Get().Volume()
		curMuted := media.Get().Muted()
		if curVol != lastVol || curMuted != lastMuted {
			lastVol = curVol
			lastMuted = curMuted
			volUntil = now.Add(2500 * time.Millisecond)
		}

		m.mu.Lock()
		enabled := m.enabled
		autoBrt := m.autoBrt
		manualBrt := m.manualBrt
		minBrt := m.minBrt
		maxBrt := m.maxBrt
		nightBrt := m.nightBrt
		nightMode := m.nightMode
		clock24 := m.clock24
		if m.tempText != "" && !m.tempUntil.IsZero() && now.After(m.tempUntil) {
			m.tempText = ""
			m.tempUntil = time.Time{}
			m.scrollPos = 0
		}
		activeText := m.tempText
		if activeText == "" {
			activeText = m.staticText
		}
		if activeText != m.lastText {
			m.lastText = activeText
			m.scrollPos = 0
		}
		scrollPos := m.scrollPos
		m.mu.Unlock()

		var grid [matrixCols][matrixRows]uint8
		if !enabled {
			if lastBrt != 0 {
				if err := writeBrightness(frames, 0); err != nil {
					slog.Warn("clock brightness off failed", "err", err)
				} else {
					lastBrt = 0
					lastLevel = -1
				}
				m.brightnessSensor.Set(0)
			}
			_ = writeGrid(frames, grid, false, false)
		} else {

			level := float64(manualBrt)

			if autoBrt {
				level = math.Max(float64(minBrt),
					math.Min(float64(maxBrt), filteredBrt))
			}

			if nightMode {
				level = float64(nightBrt)
			}
			level = quietLevel(level, nightBrt, config.Quiet())

			// Preserve fractional brightness in low-current mode.
			if math.Abs(level-lastLevel) >= 0.1 || lastBrt <= 0 {
				if err := applyDimming(frames, level,
					currentSupported, &current); err != nil {
					slog.Warn("clock dimming failed", "err", err)
					lastLevel = -1
				} else {
					lastLevel = level
					lastBrt = int(math.Round(level))
					m.brightnessSensor.Set(float32(level * 100 / 255))
				}
			}

			if now.Before(volUntil) {
				renderVolume(&grid, curVol, curMuted)
			} else if activeText == "" {
				renderClock(&grid, now, clock24)
			} else {
				cols := renderStringColumns(activeText)
				if len(cols) <= matrixCols {
					offset := (matrixCols - len(cols)) / 2
					for x, col := range cols {
						grid[offset+x] = col
					}
				} else {
					// Smooth horizontal scroll with padding on both sides.
					pad := matrixCols
					total := pad + len(cols) + 6
					pos := scrollPos % total
					for x := 0; x < matrixCols; x++ {
						src := pos + x - pad
						if src >= 0 && src < len(cols) {
							grid[x] = cols[src]
						}
					}
					m.mu.Lock()
					if now.Sub(lastScrollAt) >= 120*time.Millisecond {
						m.scrollPos = (scrollPos + 1) % total
						lastScrollAt = now
					}
					m.mu.Unlock()
				}
			}
			_ = writeGrid(frames, grid, timerOn, alarmOn)
		}

		select {
		case <-ctx.Done():
			return nil
		case <-m.notifyCh:
		case <-tick.C:
		}
	}
}

func renderVolume(grid *[matrixCols][matrixRows]uint8, step int, muted bool) {
	var cols [][matrixRows]uint8
	if muted {
		cols = renderStringColumns("MUTE")
	} else {
		pct := 0
		if speaker.VolumeSteps > 0 {
			pct = (step*100 + speaker.VolumeSteps/2) / speaker.VolumeSteps
		}
		if pct < 0 {
			pct = 0
		}
		if pct > 100 {
			pct = 100
		}
		// 3x5 speaker glyph + 2-column gap + percentage (0%..100%, max 20 cols).
		cols = append(cols, renderStringColumns("🔊")...)
		cols = append(cols, [matrixRows]uint8{}, [matrixRows]uint8{})
		cols = append(cols, renderStringColumns(fmt.Sprintf("%d%%", pct))...)
	}
	if len(cols) > matrixCols {
		cols = cols[:matrixCols]
	}
	offset := (matrixCols - len(cols)) / 2
	for x, col := range cols {
		grid[offset+x] = col
	}
}

func renderClock(grid *[matrixCols][matrixRows]uint8, now time.Time, clock24 bool) {
	format := "0304"
	if clock24 {
		format = "1504"
	}
	s := now.Format(format)
	drawClockDigit(grid, 0, rune(s[0]))
	drawClockDigit(grid, 5, rune(s[1]))
	if now.Second()%2 == 0 {
		grid[10][1] = 0xff
		grid[10][3] = 0xff
	}
	drawClockDigit(grid, 12, rune(s[2]))
	drawClockDigit(grid, 17, rune(s[3]))
}

// 4x5 clock digits (designed to fill all 21 columns cleanly: 4+1+4+1+1+1+4+1+4 = 21).
var clockDigits = map[rune][5]uint8{
	'0': {0b0110, 0b1001, 0b1001, 0b1001, 0b0110},
	'1': {0b0010, 0b0110, 0b0010, 0b0010, 0b0111},
	'2': {0b1110, 0b0001, 0b0110, 0b1000, 0b1111},
	'3': {0b1110, 0b0001, 0b0110, 0b0001, 0b1110},
	'4': {0b1001, 0b1001, 0b1111, 0b0001, 0b0001},
	'5': {0b1111, 0b1000, 0b1110, 0b0001, 0b1110},
	'6': {0b0111, 0b1000, 0b1110, 0b1001, 0b0110},
	'7': {0b1111, 0b0001, 0b0010, 0b0100, 0b0100},
	'8': {0b0110, 0b1001, 0b0110, 0b1001, 0b0110},
	'9': {0b0110, 0b1001, 0b0111, 0b0001, 0b1110},
}

func drawClockDigit(grid *[matrixCols][matrixRows]uint8, x0 int, ch rune) {
	g, ok := clockDigits[ch]
	if !ok {
		return
	}
	for row := 0; row < 5; row++ {
		for dx := 0; dx < 4; dx++ {
			if (g[row]>>(3-dx))&1 != 0 {
				grid[x0+dx][row] = 0xff
			}
		}
	}
}

// Proportional 5-row bitmap font for text/symbols (each entry is a slice of row bitmasks + width).
type glyph struct {
	w uint8
	r [5]uint8
}

var textFont = map[rune]glyph{
	' ': {2, [5]uint8{0, 0, 0, 0, 0}},
	'0': {3, [5]uint8{0b111, 0b101, 0b101, 0b101, 0b111}},
	'1': {3, [5]uint8{0b010, 0b110, 0b010, 0b010, 0b111}},
	'2': {3, [5]uint8{0b111, 0b001, 0b111, 0b100, 0b111}},
	'3': {3, [5]uint8{0b111, 0b001, 0b111, 0b001, 0b111}},
	'4': {3, [5]uint8{0b101, 0b101, 0b111, 0b001, 0b001}},
	'5': {3, [5]uint8{0b111, 0b100, 0b111, 0b001, 0b111}},
	'6': {3, [5]uint8{0b111, 0b100, 0b111, 0b101, 0b111}},
	'7': {3, [5]uint8{0b111, 0b001, 0b010, 0b010, 0b010}},
	'8': {3, [5]uint8{0b111, 0b101, 0b111, 0b101, 0b111}},
	'9': {3, [5]uint8{0b111, 0b101, 0b111, 0b001, 0b111}},
	'A': {3, [5]uint8{0b010, 0b101, 0b111, 0b101, 0b101}},
	'B': {3, [5]uint8{0b110, 0b101, 0b110, 0b101, 0b110}},
	'C': {3, [5]uint8{0b011, 0b100, 0b100, 0b100, 0b011}},
	'D': {3, [5]uint8{0b110, 0b101, 0b101, 0b101, 0b110}},
	'E': {3, [5]uint8{0b111, 0b100, 0b110, 0b100, 0b111}},
	'F': {3, [5]uint8{0b111, 0b100, 0b110, 0b100, 0b100}},
	'G': {3, [5]uint8{0b011, 0b100, 0b101, 0b101, 0b011}},
	'H': {3, [5]uint8{0b101, 0b101, 0b111, 0b101, 0b101}},
	'I': {3, [5]uint8{0b111, 0b010, 0b010, 0b010, 0b111}},
	'J': {3, [5]uint8{0b001, 0b001, 0b001, 0b101, 0b010}},
	'K': {3, [5]uint8{0b101, 0b101, 0b110, 0b101, 0b101}},
	'L': {3, [5]uint8{0b100, 0b100, 0b100, 0b100, 0b111}},
	'M': {5, [5]uint8{0b10001, 0b11011, 0b10101, 0b10001, 0b10001}},
	'N': {4, [5]uint8{0b1001, 0b1101, 0b1011, 0b1001, 0b1001}},
	'O': {3, [5]uint8{0b010, 0b101, 0b101, 0b101, 0b010}},
	'P': {3, [5]uint8{0b110, 0b101, 0b110, 0b100, 0b100}},
	'Q': {4, [5]uint8{0b0110, 0b1001, 0b1001, 0b1010, 0b0101}},
	'R': {3, [5]uint8{0b110, 0b101, 0b110, 0b101, 0b101}},
	'S': {3, [5]uint8{0b011, 0b100, 0b010, 0b001, 0b110}},
	'T': {3, [5]uint8{0b111, 0b010, 0b010, 0b010, 0b010}},
	'U': {3, [5]uint8{0b101, 0b101, 0b101, 0b101, 0b111}},
	'V': {3, [5]uint8{0b101, 0b101, 0b101, 0b101, 0b010}},
	'W': {5, [5]uint8{0b10001, 0b10001, 0b10101, 0b11011, 0b10001}},
	'X': {3, [5]uint8{0b101, 0b101, 0b010, 0b101, 0b101}},
	'Y': {3, [5]uint8{0b101, 0b101, 0b010, 0b010, 0b010}},
	'Z': {3, [5]uint8{0b111, 0b001, 0b010, 0b100, 0b111}},
	'Ä': {3, [5]uint8{0b101, 0b000, 0b111, 0b101, 0b101}},
	'Ö': {3, [5]uint8{0b101, 0b000, 0b111, 0b101, 0b111}},
	'Ü': {3, [5]uint8{0b101, 0b000, 0b101, 0b101, 0b111}},
	'ß': {3, [5]uint8{0b010, 0b101, 0b110, 0b101, 0b110}},
	':': {1, [5]uint8{0, 1, 0, 1, 0}},
	'.': {1, [5]uint8{0, 0, 0, 0, 1}},
	',': {2, [5]uint8{0, 0, 0, 0b01, 0b10}},
	'-': {3, [5]uint8{0, 0, 0b111, 0, 0}},
	'+': {3, [5]uint8{0, 0b010, 0b111, 0b010, 0}},
	'!': {1, [5]uint8{1, 1, 1, 0, 1}},
	'?': {3, [5]uint8{0b110, 0b001, 0b010, 0b000, 0b010}},
	'/': {3, [5]uint8{0b001, 0b001, 0b010, 0b100, 0b100}},
	'%': {3, [5]uint8{0b101, 0b001, 0b010, 0b100, 0b101}},
	'°': {2, [5]uint8{0b11, 0b11, 0, 0, 0}},
	'=': {3, [5]uint8{0, 0b111, 0, 0b111, 0}},
	'(': {2, [5]uint8{0b01, 0b10, 0b10, 0b10, 0b01}},
	')': {2, [5]uint8{0b10, 0b01, 0b01, 0b01, 0b10}},
	'<': {3, [5]uint8{0b001, 0b010, 0b100, 0b010, 0b001}},
	'>': {3, [5]uint8{0b100, 0b010, 0b001, 0b010, 0b100}},
	'♥': {5, [5]uint8{0b01010, 0b11111, 0b11111, 0b01110, 0b00100}},
	'🔊': {3, [5]uint8{0b001, 0b111, 0b111, 0b111, 0b001}},
}

func renderStringColumns(s string) [][matrixRows]uint8 {
	var cols [][matrixRows]uint8
	runes := []rune(s)
	for i, ch := range runes {
		if ch != 'ß' {
			ch = unicode.ToUpper(ch)
		}
		g, ok := textFont[ch]
		if !ok {
			g = textFont[' ']
		}
		for dx := 0; dx < int(g.w); dx++ {
			var col [matrixRows]uint8
			shift := int(g.w) - 1 - dx
			for row := 0; row < matrixRows; row++ {
				if (g.r[row]>>shift)&1 != 0 {
					col[row] = 0xff
				}
			}
			cols = append(cols, col)
		}
		if i+1 < len(runes) {
			cols = append(cols, [matrixRows]uint8{})
		}
	}
	return cols
}
