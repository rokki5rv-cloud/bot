package main

import (
	"bytes"
	"database/sql"
	"fmt"
	"strings"

	"github.com/wcharczuk/go-chart/v2"
	"github.com/wcharczuk/go-chart/v2/drawing"
)

type inboundTraffic struct {
	name string
	up   float64
	down float64
}

func getInboundTraffic(db *sql.DB) ([]inboundTraffic, error) {
	rows, err := db.Query(`
		SELECT COALESCE(NULLIF(i.remark,''), i.tag) as name,
		       COALESCE(SUM(ct.up),0)/1073741824.0 as up_gb,
		       COALESCE(SUM(ct.down),0)/1073741824.0 as down_gb
		FROM inbounds i
		LEFT JOIN client_traffics ct ON ct.inbound_id = i.id
		WHERE i.enable = 1 AND i.protocol != 'http'
		GROUP BY i.id
		ORDER BY up_gb + down_gb DESC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var result []inboundTraffic
	for rows.Next() {
		var it inboundTraffic
		if err := rows.Scan(&it.name, &it.up, &it.down); err != nil {
			continue
		}
		result = append(result, it)
	}
	return result, nil
}

func stripFlags(s string) string {
	var out []rune
	for _, r := range s {
		if r >= 0x1F1E6 && r <= 0x1F1FF {
			continue
		}
		out = append(out, r)
	}
	res := strings.TrimSpace(string(out))
	if res == "" {
		return s
	}
	return res
}

func buildTrafficChart(data []inboundTraffic) ([]byte, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("no traffic data")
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

	graph := chart.BarChart{
		Title:    "Traffic per inbound (GB)",
		Width:    1200,
		Height:   600,
		BarWidth: 60,
	}

	for i, it := range data {
		graph.Bars = append(graph.Bars, chart.Value{
			Label: stripFlags(it.name),
			Value: it.up + it.down,
			Style: chart.Style{
				FillColor:   colors[i%len(colors)],
				StrokeColor: colors[i%len(colors)],
				StrokeWidth: 1,
			},
		})
	}

	var buf bytes.Buffer
	if err := graph.Render(chart.PNG, &buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
