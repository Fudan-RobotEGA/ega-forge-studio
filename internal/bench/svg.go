package bench

import (
	"fmt"
	"math"
	"strings"
)

const (
	svgFont      = "font-family=\"-apple-system, Segoe UI, Helvetica, Arial, sans-serif\""
	svgAxisColor = "#94a3b8"
	svgTextColor = "#334155"
	svgGridColor = "#e2e8f0"
)

// chartSeries 是折线图的一条序列。
type chartSeries struct {
	Name  string
	Color string
	X     []float64
	Y     []float64
}

// chartOptions 描述一张图。
type chartOptions struct {
	Title string
	XName string
	YName string
	LogX  bool
	LogY  bool
	Band  bool
}

func svgNumber(value float64) string {
	return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.2f", value), "0"), ".")
}

func svgEscape(text string) string {
	replacer := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "\"", "&quot;")
	return replacer.Replace(text)
}

func transform(value float64, logarithmic bool) float64 {
	if logarithmic {
		if value <= 0 {
			return math.NaN()
		}
		return math.Log10(value)
	}
	return value
}

func niceRange(lowest float64, highest float64) (float64, float64) {
	if math.IsNaN(lowest) || math.IsNaN(highest) {
		return 0, 1
	}
	if highest-lowest < 1e-12 {
		pad := math.Max(math.Abs(highest)*0.05, 1e-6)
		return lowest - pad, highest + pad
	}
	pad := (highest - lowest) * 0.06
	return lowest - pad, highest + pad
}

func project(value float64, lowest float64, highest float64, start float64, length float64) float64 {
	if highest-lowest < 1e-12 {
		return start + length/2
	}
	return start + (value-lowest)/(highest-lowest)*length
}

// axisTicks 返回坐标轴刻度位置；对数轴取整数个十进制数量级。
func axisTicks(lowest float64, highest float64, logarithmic bool) []float64 {
	if math.IsNaN(lowest) || math.IsNaN(highest) || math.IsInf(lowest, 0) || math.IsInf(highest, 0) {
		return nil
	}
	if logarithmic {
		start := math.Ceil(lowest)
		end := math.Floor(highest)
		if end <= start {
			return []float64{lowest, highest}
		}
		count := int(end-start) + 1
		step := 1
		for count/step > 6 {
			step++
		}
		ticks := make([]float64, 0, count)
		for value := start; value <= end+1e-9; value += float64(step) {
			ticks = append(ticks, value)
		}
		return ticks
	}
	return linearTicks(lowest, highest)
}

// linearTicks 把线性轴刻度落在 1/2/2.5/5 的整数倍上，避免出现 -0.3 这类读数。
func linearTicks(lowest float64, highest float64) []float64 {
	span := highest - lowest
	if !(span > 0) || math.IsInf(span, 0) {
		return []float64{lowest}
	}
	raw := span / 4
	magnitude := math.Pow(10, math.Floor(math.Log10(raw)))
	normalized := raw / magnitude
	step := 10.0
	switch {
	case normalized <= 1:
		step = 1
	case normalized <= 2:
		step = 2
	case normalized <= 2.5:
		step = 2.5
	case normalized <= 5:
		step = 5
	}
	step *= magnitude
	ticks := make([]float64, 0, 8)
	for value := math.Ceil(lowest/step) * step; value <= highest+1e-9; value += step {
		ticks = append(ticks, value)
	}
	if len(ticks) == 0 {
		ticks = append(ticks, lowest, highest)
	}
	return ticks
}

// tickStep 返回相邻刻度的间距，用于决定标签小数位。
func tickStep(ticks []float64, logarithmic bool) float64 {
	if len(ticks) < 2 {
		return 0
	}
	if logarithmic {
		return math.Pow(10, math.Floor((ticks[0]+ticks[1])/2))
	}
	return math.Abs(ticks[1] - ticks[0])
}

func tickLabel(value float64, logarithmic bool, integer bool, step float64) string {
	if logarithmic {
		return fmt.Sprintf("%.0e", math.Pow(10, value))
	}
	if integer {
		return fmt.Sprintf("%.0f", value)
	}
	if value == 0 {
		return "0"
	}
	magnitude := math.Abs(value)
	if magnitude >= 1e5 {
		return fmt.Sprintf("%.1e", value)
	}
	if step <= 0 {
		return svgNumber(value)
	}
	decimals := int(math.Ceil(-math.Log10(step)))
	if decimals < 0 {
		decimals = 0
	}
	if decimals > 6 {
		decimals = 6
	}
	return fmt.Sprintf("%.*f", decimals, value)
}

func fillStyle(color string, opacity float64) string {
	return fmt.Sprintf("fill=\"%s\" fill-opacity=\"%.2f\"", color, opacity)
}

func polyline(xs []float64, ys []float64, xMin, xMax, yMin, yMax, left, top, width, height float64) string {
	var builder strings.Builder
	started := false
	for index := range xs {
		if index >= len(ys) {
			break
		}
		x := project(xs[index], xMin, xMax, left, width)
		y := project(ys[index], yMin, yMax, top+height, -height)
		move := "L"
		if !started {
			move = "M"
			started = true
		}
		fmt.Fprintf(&builder, "%s%.2f,%.2f", move, x, y)
	}
	return builder.String()
}

// renderChart 画一张带坐标轴、网格和图例的折线图；Band 模式把两条序列画成带状。
func renderChart(options chartOptions, series []chartSeries, width float64, height float64) string {
	const left = 62.0
	const top = 36.0
	const right = 20.0
	const bottom = 46.0
	plotWidth := width - left - right
	plotHeight := height - top - bottom

	xLowest, xHighest := math.Inf(1), math.Inf(-1)
	yLowest, yHighest := math.Inf(1), math.Inf(-1)
	for _, entry := range series {
		for index := range entry.X {
			x := transform(entry.X[index], options.LogX)
			if !math.IsNaN(x) {
				if x < xLowest {
					xLowest = x
				}
				if x > xHighest {
					xHighest = x
				}
			}
			if index >= len(entry.Y) {
				continue
			}
			y := transform(entry.Y[index], options.LogY)
			if !math.IsNaN(y) {
				if y < yLowest {
					yLowest = y
				}
				if y > yHighest {
					yHighest = y
				}
			}
		}
	}
	if math.IsInf(xLowest, 0) || math.IsInf(yLowest, 0) {
		var empty strings.Builder
		fmt.Fprintf(&empty, "<svg viewBox=\"0 0 %.0f %.0f\" xmlns=\"http://www.w3.org/2000/svg\">", width, height)
		fmt.Fprintf(&empty, "<text x=\"%.0f\" y=\"22\" %s font-size=\"14\" font-weight=\"600\" fill=\"%s\">%s</text>",
			left, svgFont, svgTextColor, svgEscape(options.Title))
		fmt.Fprintf(&empty, "<text x=\"%.1f\" y=\"%.1f\" %s font-size=\"12\" fill=\"%s\" text-anchor=\"middle\">无数据</text>",
			left+plotWidth/2, top+plotHeight/2, svgFont, svgAxisColor)
		empty.WriteString("</svg>")
		return empty.String()
	}
	xMin, xMax := niceRange(xLowest, xHighest)
	yMin, yMax := niceRange(yLowest, yHighest)

	var builder strings.Builder
	fmt.Fprintf(&builder, "<svg viewBox=\"0 0 %.0f %.0f\" xmlns=\"http://www.w3.org/2000/svg\">", width, height)
	fmt.Fprintf(&builder, "<text x=\"%.0f\" y=\"22\" %s font-size=\"14\" font-weight=\"600\" fill=\"%s\">%s</text>",
		left, svgFont, svgTextColor, svgEscape(options.Title))

	yTicks := axisTicks(yMin, yMax, options.LogY)
	yStep := tickStep(yTicks, options.LogY)
	for _, tick := range yTicks {
		y := project(tick, yMin, yMax, top+plotHeight, -plotHeight)
		fmt.Fprintf(&builder, "<line x1=\"%.1f\" y1=\"%.1f\" x2=\"%.1f\" y2=\"%.1f\" stroke=\"%s\" stroke-width=\"1\"/>",
			left, y, left+plotWidth, y, svgGridColor)
		fmt.Fprintf(&builder, "<text x=\"%.1f\" y=\"%.1f\" %s font-size=\"11\" fill=\"%s\" text-anchor=\"end\">%s</text>",
			left-8, y+4, svgFont, svgTextColor, tickLabel(tick, options.LogY, false, yStep))
	}
	xTicks := axisTicks(xMin, xMax, options.LogX)
	xStep := tickStep(xTicks, options.LogX)
	for _, tick := range xTicks {
		x := project(tick, xMin, xMax, left, plotWidth)
		fmt.Fprintf(&builder, "<line x1=\"%.1f\" y1=\"%.1f\" x2=\"%.1f\" y2=\"%.1f\" stroke=\"%s\" stroke-width=\"1\"/>",
			x, top, x, top+plotHeight, svgGridColor)
		fmt.Fprintf(&builder, "<text x=\"%.1f\" y=\"%.1f\" %s font-size=\"11\" fill=\"%s\" text-anchor=\"middle\">%s</text>",
			x, top+plotHeight+16, svgFont, svgTextColor, tickLabel(tick, options.LogX, false, xStep))
	}

	if options.Band && len(series) >= 2 {
		lower := series[0]
		upper := series[1]
		var band strings.Builder
		for index := range lower.X {
			if index >= len(lower.Y) {
				break
			}
			x := project(transform(lower.X[index], options.LogX), xMin, xMax, left, plotWidth)
			y := project(transform(lower.Y[index], options.LogY), yMin, yMax, top+plotHeight, -plotHeight)
			move := "L"
			if index == 0 {
				move = "M"
			}
			fmt.Fprintf(&band, "%s%.2f,%.2f", move, x, y)
		}
		for index := len(upper.Y) - 1; index >= 0; index-- {
			if index >= len(upper.X) {
				continue
			}
			x := project(transform(upper.X[index], options.LogX), xMin, xMax, left, plotWidth)
			y := project(transform(upper.Y[index], options.LogY), yMin, yMax, top+plotHeight, -plotHeight)
			fmt.Fprintf(&band, "L%.2f,%.2f", x, y)
		}
		fmt.Fprintf(&builder, "<path d=\"%sZ\" fill=\"#bfdbfe\" fill-opacity=\"0.75\" stroke=\"none\"/>", band.String())
	}

	for _, entry := range series {
		if options.Band {
			break
		}
		xs := make([]float64, 0, len(entry.X))
		ys := make([]float64, 0, len(entry.Y))
		for index := range entry.X {
			if index >= len(entry.Y) {
				break
			}
			x := transform(entry.X[index], options.LogX)
			y := transform(entry.Y[index], options.LogY)
			if math.IsNaN(x) || math.IsNaN(y) {
				continue
			}
			xs = append(xs, x)
			ys = append(ys, y)
		}
		if len(xs) == 0 {
			continue
		}
		fmt.Fprintf(&builder, "<path d=\"%s\" fill=\"none\" stroke=\"%s\" stroke-width=\"1.6\"/>",
			polyline(xs, ys, xMin, xMax, yMin, yMax, left, top, plotWidth, plotHeight), entry.Color)
	}

	if options.Band {
		meanY := make([]float64, 0, len(series[0].Y))
		for index := range series[0].Y {
			if index >= len(series[1].Y) {
				break
			}
			meanY = append(meanY, (series[0].Y[index]+series[1].Y[index])/2)
		}
		fmt.Fprintf(&builder, "<path d=\"%s\" fill=\"none\" stroke=\"#1d4ed8\" stroke-width=\"1\"/>",
			polyline(series[0].X, meanY, xMin, xMax, yMin, yMax, left, top, plotWidth, plotHeight))
	} else {
		legendWidth := 0.0
		for _, entry := range series {
			legendWidth += 18 + 6.4*float64(len(entry.Name)) + 12
		}
		legendX := left + plotWidth - legendWidth
		if legendX < left {
			legendX = left
		}
		legendY := 22.0
		for _, entry := range series {
			fmt.Fprintf(&builder, "<rect x=\"%.1f\" y=\"%.1f\" width=\"10\" height=\"10\" fill=\"%s\"/>",
				legendX, legendY-8, entry.Color)
			fmt.Fprintf(&builder, "<text x=\"%.1f\" y=\"%.1f\" %s font-size=\"11\" fill=\"%s\">%s</text>",
				legendX+14, legendY+4, svgFont, svgTextColor, svgEscape(entry.Name))
			legendX += 18 + 6.4*float64(len(entry.Name)) + 12
		}
	}

	fmt.Fprintf(&builder, "<text x=\"%.1f\" y=\"%.1f\" %s font-size=\"11\" fill=\"%s\" text-anchor=\"middle\">%s</text>",
		left+plotWidth/2, height-8, svgFont, svgAxisColor, svgEscape(options.XName))
	fmt.Fprintf(&builder, "<text x=\"%.1f\" y=\"%.1f\" %s font-size=\"11\" fill=\"%s\" text-anchor=\"middle\" transform=\"rotate(-90 15 %.1f)\">%s</text>",
		15.0, top+plotHeight/2, svgFont, svgAxisColor, top+plotHeight/2, svgEscape(options.YName))
	builder.WriteString("</svg>")
	return builder.String()
}

// renderHistogram 画采样间隔直方图；横轴按区间值定位，不会因为空桶而拉伸。
func renderHistogram(title string, xName string, bins []HistBin, width float64, height float64) string {
	const left = 62.0
	const top = 36.0
	const right = 20.0
	const bottom = 52.0
	plotWidth := width - left - right
	plotHeight := height - top - bottom

	var builder strings.Builder
	fmt.Fprintf(&builder, "<svg viewBox=\"0 0 %.0f %.0f\" xmlns=\"http://www.w3.org/2000/svg\">", width, height)
	fmt.Fprintf(&builder, "<text x=\"%.0f\" y=\"22\" %s font-size=\"14\" font-weight=\"600\" fill=\"%s\">%s</text>",
		left, svgFont, svgTextColor, svgEscape(title))
	if len(bins) == 0 {
		builder.WriteString("</svg>")
		return builder.String()
	}

	highest := 0.0
	for _, entry := range bins {
		if float64(entry.Count) > highest {
			highest = float64(entry.Count)
		}
	}
	if highest == 0 {
		highest = 1
	}
	lowest := bins[0].LowerMS
	topValue := bins[len(bins)-1].UpperMS
	if topValue-lowest < 1e-9 {
		topValue = lowest + 1e-3
	}

	for _, tick := range axisTicks(0, highest, false) {
		y := project(tick, 0, highest, top+plotHeight, -plotHeight)
		fmt.Fprintf(&builder, "<line x1=\"%.1f\" y1=\"%.1f\" x2=\"%.1f\" y2=\"%.1f\" stroke=\"%s\" stroke-width=\"1\"/>",
			left, y, left+plotWidth, y, svgGridColor)
		fmt.Fprintf(&builder, "<text x=\"%.1f\" y=\"%.1f\" %s font-size=\"11\" fill=\"%s\" text-anchor=\"end\">%s</text>",
			left-8, y+4, svgFont, svgTextColor, tickLabel(tick, false, true, 0))
	}
	for index := 0; index <= 4; index++ {
		value := lowest + (topValue-lowest)*float64(index)/4
		x := project(value, lowest, topValue, left, plotWidth)
		fmt.Fprintf(&builder, "<line x1=\"%.1f\" y1=\"%.1f\" x2=\"%.1f\" y2=\"%.1f\" stroke=\"%s\" stroke-width=\"1\"/>",
			x, top, x, top+plotHeight, svgGridColor)
		fmt.Fprintf(&builder, "<text x=\"%.1f\" y=\"%.1f\" %s font-size=\"11\" fill=\"%s\" text-anchor=\"middle\">%.3f</text>",
			x, top+plotHeight+16, svgFont, svgTextColor, value)
	}
	for _, entry := range bins {
		x := project(entry.LowerMS, lowest, topValue, left, plotWidth)
		barWidth := plotWidth * (entry.UpperMS - entry.LowerMS) / (topValue - lowest)
		if barWidth < 1 {
			barWidth = 1
		}
		barHeight := float64(entry.Count) / highest * plotHeight
		fmt.Fprintf(&builder, "<rect x=\"%.2f\" y=\"%.2f\" width=\"%.2f\" height=\"%.2f\" %s/>",
			x, top+plotHeight-barHeight, barWidth, barHeight, fillStyle("#3b82f6", 0.8))
	}
	fmt.Fprintf(&builder, "<text x=\"%.1f\" y=\"%.1f\" %s font-size=\"11\" fill=\"%s\" text-anchor=\"middle\">%s</text>",
		left+plotWidth/2, height-8, svgFont, svgAxisColor, svgEscape(xName))
	builder.WriteString("</svg>")
	return builder.String()
}
