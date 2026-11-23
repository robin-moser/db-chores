package main

import (
	"context"
	"errors"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/robin-moser/db-chores/internal/backup"
)

func TestScheduleTimeZone(t *testing.T) {
	for _, tt := range []struct {
		name, expression, zone string
		after, want            time.Time
	}{
		{
			name:       "UTC by default",
			expression: "30 2 * * *",
			after:      time.Date(2024, 3, 10, 0, 0, 0, 0, time.UTC),
			want:       time.Date(2024, 3, 10, 2, 30, 0, 0, time.UTC),
		},
		{
			name:       "skip nonexistent local time",
			expression: "30 2 * * *",
			zone:       "Europe/Berlin",
			after:      time.Date(2024, 3, 31, 0, 0, 0, 0, time.UTC),
			want:       time.Date(2024, 4, 1, 0, 30, 0, 0, time.UTC),
		},
		{
			name:       "repeat ambiguous local time",
			expression: "30 2 * * *",
			zone:       "Europe/Berlin",
			after:      time.Date(2024, 10, 27, 0, 30, 0, 0, time.UTC),
			want:       time.Date(2024, 10, 27, 1, 30, 0, 0, time.UTC),
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			schedule, zone, err := parseSchedule(tt.expression, tt.zone)
			if err != nil {
				t.Fatal(err)
			}
			if got := schedule.Next(tt.after.In(zone)); !got.Equal(tt.want) {
				t.Fatalf("next run = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestRunScheduled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		schedule, zone, err := parseSchedule("* * * * *", "Europe/Berlin")
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now().Truncate(time.Minute)
		ctx, cancel := context.WithTimeout(t.Context(), 6*time.Minute)
		defer cancel()

		active := make(chan struct{})
		done := make(chan error, 1)
		var runs []time.Duration
		go func() {
			done <- runScheduled(ctx, schedule, zone, func(ctx context.Context) error {
				runs = append(runs, time.Since(start))
				switch len(runs) {
				case 1:
					time.Sleep(65 * time.Second)
					return errors.New("failed backup")
				case 2:
					return backup.ErrBusy
				case 3:
					close(active)
					<-ctx.Done()
					return ctx.Err()
				default:
					return nil
				}
			})
		}()
		select {
		case <-active:
			cancel()
		case <-ctx.Done():
			t.Fatal("third job did not start")
		}
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		want := []time.Duration{time.Minute, 3 * time.Minute, 4 * time.Minute}
		if !slices.Equal(runs, want) {
			t.Fatalf("jobs ran at %v, want %v", runs, want)
		}
	})
}
