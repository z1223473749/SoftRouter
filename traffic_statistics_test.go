package main

import (
	"context"
	"database/sql"
	"testing"
	"time"
)

func TestDailyTrafficUsesBeijingCalendarDays(t *testing.T) {
	zone, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`CREATE TABLE traffic (time INTEGER PRIMARY KEY, up INTEGER NOT NULL, down INTEGER NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	midnight := time.Date(2026, time.December, 1, 0, 0, 0, 0, zone)
	now := midnight.Add(2 * time.Minute)
	first := midnight.AddDate(0, 0, -6)
	for _, sample := range []struct {
		at       time.Time
		up, down int64
	}{
		{first.Add(-time.Second), 2000, 2000},
		{first, 32, 64},
		{midnight.AddDate(0, 0, -2), 0, 0},
		{midnight.Add(-time.Second), 150, 200},
		{midnight, 8, 9},
		{now, 50, 100},
		{now.Add(time.Second), 2000, 2000},
	} {
		if _, err := db.Exec(`INSERT INTO traffic VALUES (?, ?, ?)`, sample.at.Unix(), sample.up, sample.down); err != nil {
			t.Fatal(err)
		}
	}
	a := &app{db: db, zone: zone}
	daily, err := a.dailyTraffic(context.Background(), now.UTC())
	if err != nil || len(daily) != dailyTrafficDays {
		t.Fatalf("unexpected daily window: %+v, %v", daily, err)
	}
	for index, day := range daily {
		if want := first.AddDate(0, 0, index).Format(time.DateOnly); day.Date != want {
			t.Fatalf("day %d = %q, want %q", index, day.Date, want)
		}
	}
	for _, day := range daily[1:4] {
		if day.Total != nil {
			t.Fatalf("%s has no samples and should have a null total", day.Date)
		}
	}
	for index, want := range map[int]int64{0: 96, 4: 0, 5: 350, 6: 167} {
		day := daily[index]
		if day.Total == nil || *day.Total != want {
			t.Fatalf("unexpected total for %s, want %d", day.Date, want)
		}
	}
}
