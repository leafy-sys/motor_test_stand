package main

// Charts for the test page, drawn as SVG on the server: no JavaScript
// library to load (the Pi has no internet), and they print.
//
//	runningChart  main current after start-up, per cycle: the band is the
//	              lowest..highest seen, the line the mean; the start-winding
//	              current after the switch should have opened; the profile's
//	              running limits as dashed lines.
//	inrushChart   the highest main current in the inrush window, per cycle,
//	              against the profile's inrush limit.
//
// For long tests the points are buckets of cycles (history.cycleSeries),
// so a 100 000-cycle test is still ~400 points.

import (
	"fmt"
	"html/template"
	"math"
	"strings"
)

// chartSVG is an alias, not a new type: html/template only trusts the exact
// type template.HTML to be inserted unescaped.
type chartSVG = template.HTML

const (
	chW, chH               = 900.0, 260.0
	padL, padR, padT, padB = 52.0, 16.0, 14.0, 34.0
	plotW, plotH           = chW - padL - padR, chH - padT - padB
)

type series struct {
	cls    string
	points [][2]float64 // cycle, amps
}

type limit struct {
	cls, label string
	a          float64
}

// niceStep picks a tick step of 1, 2 or 5 × 10^n giving about n ticks.
func niceStep(span float64, n int) float64 {
	if span <= 0 {
		return 1
	}
	raw := span / float64(n)
	mag := math.Pow(10, math.Floor(math.Log10(raw)))
	for _, m := range []float64{1, 2, 5, 10} {
		if raw <= m*mag {
			return m * mag
		}
	}
	return 10 * mag
}

func fmtTick(v float64) string {
	if v == math.Trunc(v) {
		return thousands(int64(v))
	}
	return fmt.Sprintf("%.1f", v)
}

// drawChart renders lines, an optional min/max band, and limit lines.
func drawChart(title string, band [][3]float64, lines []series, limits []limit, x0, x1 float64) chartSVG {
	ymax := 0.0
	for _, b := range band {
		ymax = max(ymax, b[2])
	}
	for _, s := range lines {
		for _, p := range s.points {
			ymax = max(ymax, p[1])
		}
	}
	for _, l := range limits {
		ymax = max(ymax, l.a)
	}
	ystep := niceStep(ymax*1.08, 5)
	ymax = math.Ceil(ymax*1.08/ystep) * ystep
	if ymax <= 0 {
		ymax, ystep = 1, 0.2
	}
	if x1 <= x0 {
		x1 = x0 + 1
	}
	X := func(c float64) float64 { return padL + (c-x0)/(x1-x0)*plotW }
	Y := func(a float64) float64 { return padT + plotH - a/ymax*plotH }

	var b strings.Builder
	fmt.Fprintf(&b, `<svg class="chart" viewBox="0 0 %.0f %.0f" role="img" aria-label="%s">`, chW, chH, template.HTMLEscapeString(title))
	// Grid and y labels.
	for v := 0.0; v <= ymax+1e-9; v += ystep {
		y := Y(v)
		fmt.Fprintf(&b, `<line class="grid" x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f"/>`, padL, y, chW-padR, y)
		fmt.Fprintf(&b, `<text class="tick" x="%.1f" y="%.1f" text-anchor="end">%s A</text>`, padL-6, y+4, fmtTick(v))
	}
	// X ticks: cycle numbers.
	xstep := niceStep(x1-x0, 6)
	for v := math.Ceil(x0/xstep) * xstep; v <= x1+1e-9; v += xstep {
		x := X(v)
		fmt.Fprintf(&b, `<line class="axis" x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f"/>`, x, padT+plotH, x, padT+plotH+4)
		fmt.Fprintf(&b, `<text class="tick" x="%.1f" y="%.1f" text-anchor="middle">%s</text>`, x, padT+plotH+17, fmtTick(v))
	}
	fmt.Fprintf(&b, `<text class="tick" x="%.1f" y="%.1f" text-anchor="end">cycle</text>`, chW-padR, chH-3)
	fmt.Fprintf(&b, `<line class="axis" x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f"/>`, padL, padT+plotH, chW-padR, padT+plotH)

	// Band: polygon along the max values, back along the min values.
	if len(band) > 1 {
		var pts []string
		for _, p := range band {
			pts = append(pts, fmt.Sprintf("%.1f,%.1f", X(p[0]), Y(p[2])))
		}
		for i := len(band) - 1; i >= 0; i-- {
			pts = append(pts, fmt.Sprintf("%.1f,%.1f", X(band[i][0]), Y(band[i][1])))
		}
		fmt.Fprintf(&b, `<polygon class="band" points="%s"/>`, strings.Join(pts, " "))
	}
	for _, s := range lines {
		if len(s.points) == 1 { // a single cycle: a dot, not an invisible line
			p := s.points[0]
			fmt.Fprintf(&b, `<circle class="%s dot" cx="%.1f" cy="%.1f" r="3"/>`, s.cls, X(p[0]), Y(p[1]))
			continue
		}
		var pts []string
		for _, p := range s.points {
			pts = append(pts, fmt.Sprintf("%.1f,%.1f", X(p[0]), Y(p[1])))
		}
		fmt.Fprintf(&b, `<polyline class="%s" points="%s"/>`, s.cls, strings.Join(pts, " "))
	}
	for _, l := range limits {
		if l.a <= 0 {
			continue
		}
		y := Y(l.a)
		fmt.Fprintf(&b, `<line class="limit %s" x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f"/>`, l.cls, padL, y, chW-padR, y)
		fmt.Fprintf(&b, `<text class="limit-label %s" x="%.1f" y="%.1f" text-anchor="end">%s %s A</text>`,
			l.cls, chW-padR-4, y-4, template.HTMLEscapeString(l.label), fmtTick(l.a))
	}
	b.WriteString(`</svg>`)
	return chartSVG(b.String())
}

func xRange(pts []CyclePoint) (float64, float64) {
	if len(pts) == 0 {
		return 0, 1
	}
	return math.Max(0, float64(pts[0].Cycle)-1), float64(pts[len(pts)-1].Cycle)
}

func runningChart(pts []CyclePoint, p MotorProfile) chartSVG {
	if len(pts) == 0 {
		return ""
	}
	var band [][3]float64
	avg := series{cls: "s-main"}
	start := series{cls: "s-start"}
	for _, c := range pts {
		x := float64(c.Cycle)
		band = append(band, [3]float64{x, c.MainMinA, c.MainMaxA})
		avg.points = append(avg.points, [2]float64{x, c.MainAvgA})
		start.points = append(start.points, [2]float64{x, c.StartMaxA})
	}
	x0, x1 := xRange(pts)
	return drawChart("Running current per cycle", band, []series{avg, start},
		[]limit{{"l-max", "max running", p.MaxRunningA}, {"l-min", "min running", p.MinRunningA}}, x0, x1)
}

func inrushChart(pts []CyclePoint, p MotorProfile) chartSVG {
	if len(pts) == 0 {
		return ""
	}
	in := series{cls: "s-inrush"}
	for _, c := range pts {
		in.points = append(in.points, [2]float64{float64(c.Cycle), c.InrushPeakA})
	}
	x0, x1 := xRange(pts)
	return drawChart("Inrush peak per cycle", nil, []series{in}, []limit{{"l-max", "max inrush", p.MaxInrushA}}, x0, x1)
}
