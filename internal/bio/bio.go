// Package bio writes creature biographies: personality traits earned from
// daily history, lifetime totals, and anniversaries in the tank.
package bio

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/MattHbrook/Tidepool/internal/store"
	"github.com/MattHbrook/Tidepool/internal/tank"
)

// Trait is a personality a creature has earned, and why.
type Trait struct {
	Name string `json:"name"`
	Why  string `json:"why"`
}

// Lifetime totals a creature's daily history.
type Lifetime struct {
	Days      int     `json:"days"`      // days with any history
	AvgCPU    float64 `json:"avgCpu"`    // percent of a core, weighted by uptime
	PeakMem   uint64  `json:"peakMem"`   // highest daily peak
	Incidents int     `json:"incidents"` // deaths, restarts, OOMs and loops
	Uptime    float64 `json:"uptime"`    // share of tracked time it was up, 0..1
}

// Bio is everything the card shows about a creature's life.
type Bio struct {
	Traits   []Trait     `json:"traits"`
	Days     []store.Day `json:"days"` // up to the last 30, oldest first
	Lifetime Lifetime    `json:"lifetime"`
	Birthday string      `json:"birthday,omitempty"` // "1 year", "100 days"... when today is one
}

// World is what a biography needs to know about the rest of the tank.
type World struct {
	Now      time.Time
	Loc      *time.Location
	Heaviest string // key of the creature with the most memory on average over 30 days
	// Watched is how many minutes Tidepool was watching, by day. Days not in
	// it count as fully watched (or watched since midnight, for today).
	Watched map[string]int
}

// MaxTraits is how many traits a creature shows.
const MaxTraits = 4

// Write builds a biography from a creature's daily history (oldest first)
// and its recent journal (newest first).
func Write(f tank.Fish, days []store.Day, journal []tank.Entry, w World) Bio {
	b := Bio{Traits: []Trait{}, Days: lastN(days, 30), Lifetime: lifetime(days, w.Watched, w.Now, w.Loc)}
	b.Birthday = Anniversary(f.FirstSeen, w.Now, w.Loc)
	b.Traits = Traits(f, days, journal, w)
	return b
}

func lastN(days []store.Day, n int) []store.Day {
	if len(days) > n {
		days = days[len(days)-n:]
	}
	if days == nil {
		return []store.Day{}
	}
	return days
}

func lifetime(days []store.Day, watched map[string]int, now time.Time, loc *time.Location) Lifetime {
	var l Lifetime
	var cpuMin float64
	var up int
	if loc == nil {
		loc = time.Local
	}
	local := now.In(loc)
	today := local.Format(store.DayFormat)
	sinceMidnight := local.Hour()*60 + local.Minute()
	possible := 0 // minutes it could have been up
	for _, d := range days {
		switch {
		case watched[d.Day] > 0:
			// Never less than its own uptime: the two are counted a little
			// differently (per creature vs. per minute of the tank).
			possible += max(watched[d.Day], d.UpMin)
		case d.Day == today:
			possible += max(1, sinceMidnight)
		default:
			possible += 24 * 60
		}
		l.Days++
		l.Incidents += d.Incidents
		l.PeakMem = max(l.PeakMem, d.MemPeak)
		cpuMin += d.CPUAvg * float64(d.UpMin)
		up += d.UpMin
	}
	if up > 0 {
		l.AvgCPU = cpuMin / float64(up)
	}
	if possible > 0 {
		l.Uptime = math.Min(1, float64(up)/float64(possible))
	}
	return l
}

// within returns the days on or after now minus n days.
func within(days []store.Day, now time.Time, n int) []store.Day {
	cut := now.AddDate(0, 0, -n).Format(store.DayFormat)
	for i, d := range days {
		if d.Day >= cut {
			return days[i:]
		}
	}
	return nil
}

// Traits picks up to MaxTraits personalities, most telling first.
func Traits(f tank.Fish, days []store.Day, journal []tank.Entry, w World) []Trait {
	out := []Trait{}
	add := func(name, why string, args ...any) {
		if len(out) < MaxTraits {
			out = append(out, Trait{Name: name, Why: fmt.Sprintf(why, args...)})
		}
	}
	month := within(days, w.Now, 30)
	var up []store.Day // days it was actually up
	for _, d := range month {
		if d.UpMin > 0 {
			up = append(up, d)
		}
	}
	incidents := 0
	for _, d := range month {
		incidents += d.Incidents
	}
	molts := 0
	for _, e := range journal {
		if e.Kind == tank.KindMolted && w.Now.Sub(e.Time) <= 30*24*time.Hour {
			molts++
		}
	}
	age := time.Duration(0)
	if !f.FirstSeen.IsZero() {
		age = w.Now.Sub(f.FirstSeen)
	}
	avg := func(get func(store.Day) float64) float64 {
		if len(up) == 0 {
			return 0
		}
		s := 0.0
		for _, d := range up {
			s += get(d)
		}
		return s / float64(len(up))
	}
	cpu := avg(func(d store.Day) float64 { return d.CPUAvg })
	night := avg(func(d store.Day) float64 { return d.CPUNight })
	daytime := avg(func(d store.Day) float64 { return d.CPUDay })
	mem := avg(func(d store.Day) float64 { return float64(d.MemAvg) })
	roundClock := 0
	for _, d := range up {
		if d.UpMin >= 23*60 {
			roundClock++
		}
	}

	// Trouble first, then the habits that make a creature itself; steady
	// reliability is common, so it comes after them.
	if incidents >= 5 && f.State == "running" {
		add("Escape artist", "Got into trouble %d times in the last 30 days, and came back every time.", incidents)
	}
	if len(up) >= 3 {
		switch {
		case night >= 1 && night >= 2*daytime:
			add("Night owl", "Busiest between midnight and 6 am (%s of a core), quieter by day (%s).", pct(night), pct(daytime))
		case daytime >= 2 && daytime >= 2*night:
			add("Nine-to-fiver", "Works office hours (%s of a core from 9 to 6) and rests at night (%s).", pct(daytime), pct(night))
		}
		switch {
		case f.Key == w.Heaviest && mem >= 512<<20:
			add("Glutton", "Eats more memory than anyone else in the tank: about %s on an average day.", keeperBytes(uint64(mem)))
		case mem > 0 && mem < 32<<20:
			add("Featherweight", "Gets by on about %s of memory.", keeperBytes(uint64(mem)))
		}
		switch {
		case cpu >= 25:
			add("Workhorse", "Works hard all day: %s of a core on average.", pct(cpu))
		case len(up) >= 7 && cpu < 0.3:
			add("Couch potato", "Barely lifts a fin: %s of a core on average.", pct(cpu))
		}
	}
	if molts >= 3 {
		add("Fashionista", "Changed into a new image %d times in the last 30 days.", molts)
	}
	if len(month) >= 14 && incidents == 0 && roundClock*10 >= len(month)*9 {
		add("Rock solid", "Not a single crash or restart in %d days, and up around the clock.", len(month))
	}
	switch {
	case age >= 180*24*time.Hour:
		add("Old soul", "Has lived in this tank for %s.", humanAge(age))
	case age > 0 && age < 3*24*time.Hour:
		add("Newcomer", "Moved in %s ago. Still finding its way around.", humanAge(age))
	}
	return out
}

func pct(v float64) string {
	if v < 10 {
		return fmt.Sprintf("%.1f%%", v)
	}
	return fmt.Sprintf("%.0f%%", v)
}

// keeperBytes formats a size like the UI does.
func keeperBytes(b uint64) string {
	units := []string{"B", "KB", "MB", "GB", "TB"}
	v := float64(b)
	i := 0
	for v >= 1024 && i < len(units)-1 {
		v /= 1024
		i++
	}
	if v >= 10 || i == 0 {
		return fmt.Sprintf("%.0f %s", v, units[i])
	}
	return fmt.Sprintf("%.1f %s", v, units[i])
}

func humanAge(d time.Duration) string {
	days := int(d.Hours() / 24)
	switch {
	case days >= 730:
		return fmt.Sprintf("%d years", days/365)
	case days >= 365:
		return "over a year"
	case days >= 60:
		return fmt.Sprintf("%d months", days/30)
	case days >= 2:
		return fmt.Sprintf("%d days", days)
	case d >= 2*time.Hour:
		return fmt.Sprintf("%d hours", int(d.Hours()))
	default:
		return "a little while"
	}
}

// Anniversary names today's milestone for a creature first seen at
// firstSeen ("one week", "one month", "100 days", "1 year", "2 years"...),
// or "" when today isn't one. Days are counted on the local calendar.
func Anniversary(firstSeen, now time.Time, loc *time.Location) string {
	if firstSeen.IsZero() {
		return ""
	}
	if loc == nil {
		loc = time.Local
	}
	a, b := firstSeen.In(loc), now.In(loc)
	da := time.Date(a.Year(), a.Month(), a.Day(), 12, 0, 0, 0, time.UTC)
	db := time.Date(b.Year(), b.Month(), b.Day(), 12, 0, 0, 0, time.UTC)
	days := int(db.Sub(da).Hours()/24 + 0.5)
	if days <= 0 {
		return ""
	}
	if years := b.Year() - a.Year(); years >= 1 {
		month, day := a.Month(), a.Day()
		// A leap-day creature celebrates on the 28th in other years.
		if month == time.February && day == 29 && !leap(b.Year()) {
			day = 28
		}
		if b.Month() == month && b.Day() == day {
			if years == 1 {
				return "1 year"
			}
			return fmt.Sprintf("%d years", years)
		}
	}
	switch days {
	case 7:
		return "one week"
	case 30:
		return "one month"
	case 100:
		return "100 days"
	case 200:
		return "200 days"
	}
	return ""
}

func leap(y int) bool { return y%4 == 0 && (y%100 != 0 || y%400 == 0) }

// Toast is the journal line for an anniversary, like "Plex has been in the
// tank for a year today".
func Toast(nick, label string) (title, detail string) {
	title = fmt.Sprintf("%s has been in the tank for %s today", nick, forLabel(label))
	detail = "Party hats all round."
	if strings.HasSuffix(label, "year") || strings.HasSuffix(label, "years") {
		detail = "Happy birthday! Party hats all round."
	}
	return title, detail
}

func forLabel(label string) string {
	switch label {
	case "one week":
		return "a week"
	case "one month":
		return "a month"
	case "1 year":
		return "a year"
	}
	return label
}
