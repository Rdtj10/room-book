package service

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"backend/internal/model"
)

const MaxRecurringOccurrences = 52

type RecurrenceSpec struct {
	Slots      []model.TimeSlot
	DaysOfWeek []int16
	Timezone   string
	Interval   int
	UntilAt    *time.Time
}

// GenerateRecurringSlots expands a recurring booking request into concrete UTC time slots.
// Wall-clock local times are preserved across DST transitions using the requested IANA timezone.
func GenerateRecurringSlots(req model.CreateRecurringBookingRequest, now time.Time, minDur, maxDur time.Duration, maxAdvanceDays int) (RecurrenceSpec, error) {
	if err := ValidateTimeRange(req.StartTime, req.EndTime, minDur, maxDur); err != nil {
		return RecurrenceSpec{}, err
	}
	if req.StartTime.Before(now.Add(-1 * time.Minute)) {
		return RecurrenceSpec{}, model.NewAppError(model.ErrValidation, "BOOKING_IN_PAST", "Recurring series start_time cannot be in the past")
	}

	if (req.Occurrences == nil && req.UntilDate == nil) || (req.Occurrences != nil && req.UntilDate != nil) {
		return RecurrenceSpec{}, model.NewAppError(model.ErrValidation, "INVALID_RECURRENCE_END", "Specify exactly one of occurrences or until_date")
	}

	tzName := strings.TrimSpace(req.Timezone)
	if tzName == "" {
		tzName = "UTC"
	}
	loc, err := time.LoadLocation(tzName)
	if err != nil {
		return RecurrenceSpec{}, model.NewAppError(model.ErrValidation, "INVALID_TIMEZONE", "Invalid IANA timezone")
	}

	interval := req.Interval
	if interval == 0 {
		interval = 1
	}
	if interval < 1 || interval > 12 {
		return RecurrenceSpec{}, model.NewAppError(model.ErrValidation, "INVALID_INTERVAL", "Recurrence interval must be between 1 and 12")
	}

	localStart := req.StartTime.In(loc)
	duration := req.EndTime.Sub(req.StartTime)
	maxHorizon := now.UTC().AddDate(0, 0, maxAdvanceDays)

	var days []int16
	switch req.Frequency {
	case model.FrequencyDaily:
		if len(req.DaysOfWeek) > 0 {
			return RecurrenceSpec{}, model.NewAppError(model.ErrValidation, "INVALID_DAYS_OF_WEEK", "days_of_week is only valid for weekly recurrence")
		}
	case model.FrequencyWeekly:
		days, err = normalizeDaysOfWeek(req.DaysOfWeek, localStart.Weekday())
		if err != nil {
			return RecurrenceSpec{}, err
		}
	default:
		return RecurrenceSpec{}, model.NewAppError(model.ErrValidation, "INVALID_FREQUENCY", "Frequency must be daily or weekly")
	}

	targetCount := MaxRecurringOccurrences
	var untilUTC *time.Time
	if req.Occurrences != nil {
		if *req.Occurrences < 1 || *req.Occurrences > MaxRecurringOccurrences {
			return RecurrenceSpec{}, model.NewAppError(model.ErrValidation, "INVALID_OCCURRENCES", fmt.Sprintf("occurrences must be between 1 and %d", MaxRecurringOccurrences))
		}
		targetCount = *req.Occurrences
	} else if req.UntilDate != nil {
		u := req.UntilDate.UTC()
		if u.Before(req.StartTime.UTC()) {
			return RecurrenceSpec{}, model.NewAppError(model.ErrValidation, "INVALID_UNTIL_DATE", "until_date must not be before start_time")
		}
		if u.After(maxHorizon) {
			return RecurrenceSpec{}, model.NewAppError(model.ErrValidation, "BOOKING_HORIZON_EXCEEDED", fmt.Sprintf("until_date cannot exceed %d days from now", maxAdvanceDays))
		}
		untilUTC = &u
	}

	hour, min, sec := localStart.Clock()
	slots := make([]model.TimeSlot, 0, 16)

	if req.Frequency == model.FrequencyDaily {
		for k := 0; ; k++ {
			candDate := localStart.AddDate(0, 0, k*interval)
			candLocal := time.Date(candDate.Year(), candDate.Month(), candDate.Day(), hour, min, sec, 0, loc)
			candUTC := candLocal.UTC()

			if untilUTC != nil && candUTC.After(*untilUTC) {
				break
			}
			if candUTC.After(maxHorizon) {
				return RecurrenceSpec{}, model.NewAppError(model.ErrValidation, "BOOKING_HORIZON_EXCEEDED", fmt.Sprintf("Recurring occurrences cannot exceed %d days from now", maxAdvanceDays))
			}
			slots = append(slots, model.TimeSlot{
				StartTime: candUTC,
				EndTime:   candUTC.Add(duration),
			})
			if untilUTC == nil && len(slots) >= targetCount {
				break
			}
			if untilUTC != nil && len(slots) > MaxRecurringOccurrences {
				return RecurrenceSpec{}, model.NewAppError(model.ErrValidation, "RECURRING_LIMIT_EXCEEDED", fmt.Sprintf("Recurring series cannot exceed %d occurrences", MaxRecurringOccurrences))
			}
		}
	} else {
		weekStart := time.Date(localStart.Year(), localStart.Month(), localStart.Day(), 0, 0, 0, 0, loc).
			AddDate(0, 0, -int(localStart.Weekday()))
		firstUTC := req.StartTime.UTC()

		for week := 0; ; week++ {
			done := false
			for _, dow := range days {
				candDate := weekStart.AddDate(0, 0, week*7*interval+int(dow))
				candLocal := time.Date(candDate.Year(), candDate.Month(), candDate.Day(), hour, min, sec, 0, loc)
				candUTC := candLocal.UTC()

				if candUTC.Before(firstUTC) {
					continue
				}
				if untilUTC != nil && candUTC.After(*untilUTC) {
					done = true
					break
				}
				if candUTC.After(maxHorizon) {
					return RecurrenceSpec{}, model.NewAppError(model.ErrValidation, "BOOKING_HORIZON_EXCEEDED", fmt.Sprintf("Recurring occurrences cannot exceed %d days from now", maxAdvanceDays))
				}
				slots = append(slots, model.TimeSlot{
					StartTime: candUTC,
					EndTime:   candUTC.Add(duration),
				})
				if untilUTC == nil && len(slots) >= targetCount {
					done = true
					break
				}
				if untilUTC != nil && len(slots) > MaxRecurringOccurrences {
					return RecurrenceSpec{}, model.NewAppError(model.ErrValidation, "RECURRING_LIMIT_EXCEEDED", fmt.Sprintf("Recurring series cannot exceed %d occurrences", MaxRecurringOccurrences))
				}
			}
			if done {
				break
			}
		}
	}

	if len(slots) == 0 {
		return RecurrenceSpec{}, model.NewAppError(model.ErrValidation, "EMPTY_RECURRENCE", "Recurrence rules produced zero occurrences")
	}

	return RecurrenceSpec{
		Slots:      slots,
		DaysOfWeek: days,
		Timezone:   tzName,
		Interval:   interval,
		UntilAt:    untilUTC,
	}, nil
}

func normalizeDaysOfWeek(input []int, fallback time.Weekday) ([]int16, error) {
	if len(input) == 0 {
		return []int16{int16(fallback)}, nil
	}
	seen := make(map[int]struct{}, len(input))
	out := make([]int16, 0, len(input))
	for _, d := range input {
		if d < 0 || d > 6 {
			return nil, model.NewAppError(model.ErrValidation, "INVALID_DAYS_OF_WEEK", "days_of_week values must be integers from 0 (Sunday) to 6 (Saturday)")
		}
		if _, ok := seen[d]; ok {
			continue
		}
		seen[d] = struct{}{}
		out = append(out, int16(d))
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out, nil
}
