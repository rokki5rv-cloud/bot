package main

import (
	"bytes"
	"database/sql"
	"fmt"
	"time"

	"github.com/wcharczuk/go-chart/v2"
	"github.com/wcharczuk/go-chart/v2/drawing"
)

type trafficPoint struct {
	day  time.Time
	up   float64
	down float64
}

func getTrafficData(db *sql.DB, days int) (map[string][]trafficPoint, error) {
	since := time.Now().AddDate(0, 0, -days).Unix()

	rows, err := db.Query(`
		SELECT i.tag, COALESCE(NULLIF(i.remark,''), i.tag) as name,
		       DATE(ct.created_at, 'unixepoch') as day,
		       SUM(ct.up)/1073741824.0 as up_gb,
		       SUM(ct.down)/1073741824.0 as down_gb
		FROM client_traffics ct
		JOIN inbounds i ON i.id = ct.inbound_id
		WHERE ct.created_at >= ?
		GROUP BY i.id, day
		ORDER BY day
	`, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	data := make(map[string][]trafficPoint)
	for rows.Next() {
		var tag, name, dayStr string
		var up, down float64
		if err := rows.Scan(&tag, &name, &dayStr, &up, &down); err != nil {
			continue
		}
		day, err := time.Parse("2006-01-02", dayStr)
		if err != nil {
			continue
		}
		data[name] = append(data[name], trafficPoint{day: day, up: up, down: down})
	}
	return data, nil
}

func buildTrafficChart(data map[string][]trafficPoint, days int) ([]byte, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("no traffic data for last %d days", days)
	}

	end := time.Now().Truncate(24 * time.Hour)
	start := end.AddDate(0, 0, -days+1)

	graph := chart.Chart{
		Title:  fmt.Sprintf("Traffic — last %d days", days),
		Width:  1200,
		Height: 600,
		XAxis: chart.XAxis{
			Name:      "Date",
			NameStyle: chart.StyleShow(),
			Style:     chart.StyleShow(),
			ValueFormatter: func(v interface{}) string {
				if t, ok := v.(time.Time); ok {
					return t.Format("02.01")
				}
				return ""
			},
			Range: &chart.ContinuousRange{
				Min: float64(start.Unix()),
				Max: float64(end.Unix()),
			},
		},
		YAxis: chart.YAxis{
			Name:  "GB",
			Style: chart.StyleShow(),
			ValueFormatter: func(v interface{}) string {
				if f, ok := v.(float64); ok {
					return fmt.Sprintf("%.0f", f)
				}
				return ""
			},
		},
	}

	colors := []drawing.Color{
		{R: 52, G: 152, B: 219, A: 255},
		{R: 231, G: 76, B: 60, A: 255},
		{R: 46, G: 204, B: 113, A: 255},
		{R: 241, G: 196, B: 15, A: 255},
		{R: 155, G: 89, B: 182, A: 255},
		{R: 230, G: 126, B: 34, A: 255},
		{R: 26, G: 188, B: 156, A: 255},
		{R: 149, G: 165, B: 166, A: 255},
	}

	idx := 0
	for name, points := range data {
		xVals := make([]float64, 0, len(points))
		yVals := make([]float64, 0, len(points))
		for _, p := range points {
			xVals = append(xVals, float64(p.day.Unix()))
			yVals = append(yVals, p.up+p.down)
		}
		graph.Series = append(graph.Series, chart.ContinuousSeries{
			Name:    name,
			XValues: xVals,
			YValues: yVals,
			Style: chart.Style{
				Show:        true,
				StrokeColor: colors[idx%len(colors)],
				StrokeWidth: 2,
			},
		})
		idx++
	}

	graph.Elements = []chart.Renderable{
		chart.Legend(&graph),
	}

	var buf bytes.Buffer
	if err := graph.Render(chart.PNG, &buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
