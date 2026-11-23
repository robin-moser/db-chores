package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/robfig/cron/v3"
	"github.com/robin-moser/db-chores/internal/backup"
)

func parseSchedule(expression, zone string) (cron.Schedule, *time.Location, error) {
	fields := strings.Fields(expression)
	if len(fields) != 5 || strings.Contains(fields[0], "=") {
		return nil, nil, errors.New("DB_CHORES_CRON must be a five-field cron expression")
	}
	parser := cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow)
	schedule, err := parser.Parse(strings.Join(fields, " "))
	if err != nil {
		return nil, nil, fmt.Errorf("DB_CHORES_CRON: %w", err)
	}
	if zone == "" {
		zone = "UTC"
	}
	if zone == "Local" {
		return nil, nil, errors.New("DB_CHORES_TZ must be an IANA time zone")
	}
	location, err := time.LoadLocation(zone)
	if err != nil {
		return nil, nil, fmt.Errorf("DB_CHORES_TZ: %w", err)
	}
	return schedule, location, nil
}

func runScheduled(
	ctx context.Context,
	schedule cron.Schedule,
	zone *time.Location,
	job func(context.Context) error,
) error {
	for ctx.Err() == nil {
		next := schedule.Next(time.Now().In(zone))
		if next.IsZero() {
			return errors.New("DB_CHORES_CRON has no upcoming run")
		}
		log.Printf("next backup at %s (%s)", next.Format(time.RFC3339), zone)
		timer := time.NewTimer(time.Until(next))
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil
		case <-timer.C:
		}
		if ctx.Err() != nil {
			return nil
		}

		err := job(ctx)
		switch {
		case ctx.Err() != nil && errors.Is(err, ctx.Err()):
			return nil
		case errors.Is(err, backup.ErrBusy):
			log.Print("backup skipped: another run is active")
		case err != nil:
			log.Printf("backup failed: %v", err)
		default:
			log.Print("backup complete")
		}
	}
	return nil
}
