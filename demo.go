package main

import (
	"math"
	"strconv"
	"time"
)

const (
	demoWestNode = "office-wg-b"
	demoDialIP   = "203.0.113.24"
	demoNewIP    = "203.0.113.82"
)

func demoOverview(zone *time.Location, count int, seconds int64, includeConnections bool) overview {
	now := time.Now().In(zone)
	up, down, today, devices := 3.575e6, 12.525e6, int64(38600000000), 12
	start := time.Unix(now.Unix()/seconds*seconds, 0).Add(-time.Duration(count-1) * time.Duration(seconds) * time.Second)
	series := make([]trafficPoint, count)
	for i := range series {
		position := float64(i) / float64(count-1)
		wave := 6 + 8*math.Abs(math.Sin(position*34)) + 9*math.Abs(math.Sin(position*15))
		for _, peak := range []float64{.28, .55, .82, .94} {
			wave += 56 * math.Exp(-math.Pow((position-peak)/.032, 2))
		}
		factor := float64(seconds) * 1e6 / 8
		series[i] = trafficPoint{Time: start.Add(time.Duration(int64(i)*seconds) * time.Second),
			Down: int64(wave * factor), Up: int64((3 + wave*.20 + 5*math.Abs(math.Sin(position*25))) * factor)}
	}
	nodes := []nodeView{
		{ID: "office-wg", Name: "Virginia · A", Region: "us-east-1", Location: "美国弗吉尼亚", IP: "192.0.2.41", DialIP: "192.0.2.41", Health: "healthy", Latency: 168, Active: true,
			Quota: &quotaInfo{Allocated: 3072e9, Inbound: .48e12, Outbound: .68e12, Used: 1.16e12}},
		{ID: demoWestNode, Name: "Oregon · B", Region: "us-west-2", Location: "美国俄勒冈", IP: demoNewIP, DialIP: demoDialIP, Health: "healthy", Latency: 122, Active: true,
			Quota: &quotaInfo{Allocated: 3072e9, Inbound: .27e12, Outbound: .35e12, Used: .62e12}},
	}
	var rows []connectionRow
	if includeConnections {
		destinations := []string{"api.github.com", "www.apple.com", "www.youtube.com", "dns.google", "fonts.gstatic.com", "cloudflare.com"}
		sources := []string{"192.168.8.26", "192.168.8.18", "192.168.8.13", "192.168.8.40", "192.168.8.26", "192.168.8.52"}
		rows = make([]connectionRow, connectionLimit)
		for i := range rows {
			protocol := "TCP"
			if i%6 == 2 || i%6 == 3 {
				protocol = "UDP"
			}
			rows[i] = connectionRow{ID: strconv.Itoa(i + 1), Source: sources[i%len(sources)], Target: destinations[i%len(destinations)],
				Protocol: protocol, Node: nodes[i%2].ID, Up: int64(45000 * (i + 1)), Down: int64(1323000 * (i + 1)),
				Seen: now.Add(-time.Duration(i*8+4) * time.Second)}
		}
	}
	return overview{Demo: true, Gateway: "192.168.8.23", RouterOnline: true, UpdatedAt: now, Today: &today,
		UploadRate: &up, DownloadRate: &down, Devices: &devices, Nodes: nodes, Connections: rows, Traffic: series,
		Interval: seconds, Groups: 2, RoutingLabel: "双节点分流中", IPEditable: true}
}
