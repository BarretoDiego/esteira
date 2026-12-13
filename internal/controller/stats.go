package controller

import (
	"context"
	"sort"
	"time"

	"github.com/selfstream-hub/esteira/internal/store"
)

// JobStat summarizes one job or deploy over a period.
type JobStat struct {
	Repo       string `json:"repo"`
	Kind       string `json:"kind"`
	Name       string `json:"name"`
	Runs       int    `json:"runs"`
	Success    int    `json:"success"`
	Failed     int    `json:"failed"`
	Canceled   int    `json:"canceled"`
	Skipped    int    `json:"skipped"`
	Reused     int    `json:"reused"`
	P50Ms      int64  `json:"p50Ms"`
	P90Ms      int64  `json:"p90Ms"`
	SavedMs    int64  `json:"savedMs"` // time not spent thanks to reuse
	LastStatus string `json:"lastStatus"`
	LastAt     string `json:"lastAt"`
}

// Stats is the insights payload.
type Stats struct {
	Since   string    `json:"since"`
	Runs    int       `json:"runs"`
	Reused  int       `json:"reused"`
	SavedMs int64     `json:"savedMs"`
	BuildMs int64     `json:"buildMs"` // time actually spent executing
	Jobs    []JobStat `json:"jobs"`
	Daily   []Day     `json:"daily"`
}

// Day is one bar of the activity chart.
type Day struct {
	Date    string `json:"date"`
	Success int    `json:"success"`
	Failed  int    `json:"failed"`
	Reused  int    `json:"reused"`
}

// Duration returns a run's execution time, or 0 when unknown.
func Duration(r store.Run) time.Duration {
	s, err1 := time.Parse(time.RFC3339, r.StartedAt)
	f, err2 := time.Parse(time.RFC3339, r.FinishedAt)
	if err1 != nil || err2 != nil || f.Before(s) {
		return 0
	}
	return f.Sub(s)
}

// ComputeStats aggregates runs created in the last days.
func (c *Controller) ComputeStats(ctx context.Context, repo string, days int) (Stats, error) {
	if days <= 0 || days > 365 {
		days = 30
	}
	since := time.Now().UTC().AddDate(0, 0, -days)
	runs, err := c.st.RunsSince(ctx, repo, since.Format(time.RFC3339))
	if err != nil {
		return Stats{}, err
	}
	out := Stats{Since: since.Format(time.RFC3339), Jobs: []JobStat{}, Daily: []Day{}}
	byKey := map[string]*JobStat{}
	durs := map[string][]int64{}
	byDay := map[string]*Day{}
	for _, r := range runs {
		key := r.Repo + "\x00" + r.Kind + "\x00" + r.Name
		js, ok := byKey[key]
		if !ok {
			js = &JobStat{Repo: r.Repo, Kind: r.Kind, Name: r.Name}
			byKey[key] = js
		}
		js.Runs++
		out.Runs++
		js.LastStatus, js.LastAt = r.Status, r.CreatedAt
		day := r.CreatedAt
		if len(day) >= 10 {
			day = day[:10]
		}
		d, ok := byDay[day]
		if !ok {
			d = &Day{Date: day}
			byDay[day] = d
		}
		ms := Duration(r).Milliseconds()
		switch {
		case r.ReusedFrom != "":
			js.Reused++
			out.Reused++
			js.SavedMs += ms
			out.SavedMs += ms
			d.Reused++
		case r.Status == store.StatusSuccess:
			js.Success++
			d.Success++
			durs[key] = append(durs[key], ms)
			out.BuildMs += ms
		case r.Status == store.StatusFailed:
			js.Failed++
			d.Failed++
			out.BuildMs += ms
		case r.Status == store.StatusCanceled:
			js.Canceled++
		case r.Status == store.StatusSkipped:
			js.Skipped++
		}
	}
	for key, js := range byKey {
		d := durs[key]
		sort.Slice(d, func(i, j int) bool { return d[i] < d[j] })
		if len(d) > 0 {
			js.P50Ms = d[len(d)/2]
			js.P90Ms = d[(len(d)*9)/10]
		}
		out.Jobs = append(out.Jobs, *js)
	}
	sort.Slice(out.Jobs, func(i, j int) bool {
		a, b := out.Jobs[i], out.Jobs[j]
		if a.Repo != b.Repo {
			return a.Repo < b.Repo
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		return a.Name < b.Name
	})
	for i := days - 1; i >= 0; i-- {
		day := time.Now().UTC().AddDate(0, 0, -i).Format("2006-01-02")
		if d, ok := byDay[day]; ok {
			out.Daily = append(out.Daily, *d)
		} else {
			out.Daily = append(out.Daily, Day{Date: day})
		}
	}
	return out, nil
}
