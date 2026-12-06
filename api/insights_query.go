package api

import (
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/resource"
)

// What the insights routes (costs, deliveries) share: a 400 for a bad
// query, and the period as UTC days (spec 030 T021).

// badQuery is a 400 with its message.
type badQuery struct{ err error }

func (b badQuery) Error() string { return b.err.Error() }

func badQueryf(format string, args ...any) error {
	return badQuery{fmt.Errorf(format, args...)}
}

// failQuery answers a badQuery anywhere in err's chain with a 400, and
// anything else as a store error.
func failQuery(w http.ResponseWriter, r *http.Request, err error) {
	var b badQuery
	if errors.As(err, &b) {
		WriteProblem(w, http.StatusBadRequest, "invalid query", b.Error(), audit.RequestIDFrom(r.Context()))
		return
	}
	writeStoreErr(w, r, err)
}

// dayPeriod reads from and to, UTC days with to included, and returns
// [from, to) as day bounds: from defaults to defFrom and to to today. A
// from after today, a to before from, or more than maxDays days is a 400.
// The caller clamps the end to what has happened.
func dayPeriod(r *http.Request, today, defFrom time.Time, maxDays int) (from, to time.Time, err error) {
	q := r.URL.Query()
	from, to = defFrom, today.AddDate(0, 0, 1)
	fromGiven := q.Get("from") != ""
	if fromGiven {
		if from, err = resource.ParseDay(q.Get("from")); err != nil {
			return from, to, badQueryf("from: a date as YYYY-MM-DD (a UTC day)")
		}
	}
	if v := q.Get("to"); v != "" {
		day, perr := resource.ParseDay(v)
		if perr != nil {
			return from, to, badQueryf("to: a date as YYYY-MM-DD (a UTC day, included)")
		}
		to = day.AddDate(0, 0, 1)
	}
	if from.After(today) {
		return from, to, badQueryf("from: not in the future")
	}
	if !to.After(from) {
		if !fromGiven {
			return from, to, badQueryf("to: on or after from, which defaults to %s", from.Format(resource.DateLayout))
		}
		return from, to, badQueryf("to: on or after from")
	}
	if to.Sub(from) > time.Duration(maxDays)*24*time.Hour {
		return from, to, badQueryf("from, to: at most %d days", maxDays)
	}
	return from, to, nil
}
