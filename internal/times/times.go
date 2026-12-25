// Package times writes the Tidepool Times: a daily edition of what
// happened in the tank, with a headline, the clinic, changes, birthdays,
// the day's records and a creature of the day.
package times

import (
	"fmt"
	"hash/fnv"
	"sort"
	"strings"
	"time"

	"github.com/MattHbrook/Tidepool/internal/bio"
	"github.com/MattHbrook/Tidepool/internal/keeper"
	"github.com/MattHbrook/Tidepool/internal/store"
	"github.com/MattHbrook/Tidepool/internal/tank"
)

// Item is one line in a section.
type Item struct {
	Time     time.Time `json:"time"`
	Key      string    `json:"key,omitempty"`
	Nickname string    `json:"nickname,omitempty"`
	Kind     string    `json:"kind"`
	Severity string    `json:"severity"`
	Title    string    `json:"title"`
	Detail   string    `json:"detail,omitempty"`
}

// Record is one of the day's superlatives.
type Record struct {
	Award    string `json:"award"`
	Key      string `json:"key"`
	Nickname string `json:"nickname"`
	Value    string `json:"value"`
}

// Featured is the creature of the day.
type Featured struct {
	Key      string      `json:"key"`
	Nickname string      `json:"nickname"`
	Name     string      `json:"name"`
	Species  string      `json:"species"`
	Variant  string      `json:"variant"`
	Hue      int         `json:"hue"`
	Pattern  int         `json:"pattern"`
	Tone     int         `json:"tone"`
	Role     string      `json:"role"`
	Since    time.Time   `json:"since,omitzero"`
	Traits   []bio.Trait `json:"traits"`
	Blurb    string      `json:"blurb"`
}

// Clarity is the water through the day.
type Clarity struct {
	Points []store.MoodPoint `json:"points"`
	Min    int               `json:"min"`
	Avg    int               `json:"avg"`
	Max    int               `json:"max"`
}

// Edition is one day's paper.
type Edition struct {
	Date      string    `json:"date"`     // YYYY-MM-DD
	Dateline  string    `json:"dateline"` // "Thursday, December 24, 2026"
	Masthead  string    `json:"masthead"` // "The Reef Times"
	Issue     int       `json:"issue"`    // days since the tank's first entry, from 1
	Today     bool      `json:"today"`    // still being written
	Prev      string    `json:"prev,omitempty"`
	Next      string    `json:"next,omitempty"`
	Headline  string    `json:"headline"`
	Dek       string    `json:"dek"`  // the line under the headline
	Lead      string    `json:"lead"` // opening paragraph
	Overnight []Item    `json:"overnight"`
	Daytime   []Item    `json:"daytime"`
	Clinic    []Item    `json:"clinic"`
	Changes   []Item    `json:"changes"`
	Birthdays []Item    `json:"birthdays"`
	Records   []Record  `json:"records"`
	Featured  *Featured `json:"featured,omitempty"`
	Clarity   Clarity   `json:"clarity"`
	Events    int       `json:"events"`
	Trouble   int       `json:"trouble"`
	Written   time.Time `json:"written"`
}

// Input is everything an edition is written from.
type Input struct {
	Day      time.Time // any time on the edition's local day; its Location is used
	Now      time.Time
	TankName string
	First    time.Time              // the tank's first journal entry, for issue numbers
	Journal  []tank.Entry           // the day's entries, oldest first
	Days     map[string][]store.Day // daily rollups; only the edition's day is used
	Fish     []tank.Fish            // the tank now
	Clinic   []keeper.Diagnosis     // open diagnoses (today's edition only)
	Moods    []store.MoodPoint
	Bio      func(key string) []bio.Trait // traits for the creature of the day; may be nil
}

// Overnight ends at 08:00.
const morning = 8

// MaxItems caps each news section.
const MaxItems = 14

// noise is left out of the news columns.
var noise = map[string]bool{tank.KindFilled: true}

// Write builds an edition.
func Write(in Input) Edition {
	loc := in.Day.Location()
	start := time.Date(in.Day.Year(), in.Day.Month(), in.Day.Day(), 0, 0, 0, 0, loc)
	end := start.AddDate(0, 0, 1)
	nowLocal := in.Now.In(loc)
	ed := Edition{
		Date:      start.Format(store.DayFormat),
		Dateline:  start.Format("Monday, January 2, 2006"),
		Masthead:  masthead(in.TankName),
		Today:     !nowLocal.Before(start) && nowLocal.Before(end),
		Prev:      start.AddDate(0, 0, -1).Format(store.DayFormat),
		Overnight: []Item{}, Daytime: []Item{}, Clinic: []Item{}, Changes: []Item{}, Birthdays: []Item{},
		Records: []Record{}, Written: in.Now,
	}
	if nowLocal.After(end) || nowLocal.Equal(end) {
		ed.Next = end.Format(store.DayFormat)
	}
	if !in.First.IsZero() {
		f := in.First.In(loc)
		f = time.Date(f.Year(), f.Month(), f.Day(), 0, 0, 0, 0, loc)
		ed.Issue = int(start.Sub(f).Hours()/24+0.5) + 1
		if ed.Issue < 1 {
			ed.Issue = 0
			ed.Prev = ""
		}
		if ed.Issue == 1 {
			ed.Prev = ""
		}
	}
	nick := nicknames(in.Fish)
	var deaths, molts, births, diagnosed, cured []tank.Entry
	for _, e := range in.Journal {
		if e.Time.Before(start) || !e.Time.Before(end) || noise[e.Kind] {
			continue
		}
		if n := nick[e.Key]; n != "" {
			e.Nickname = n // write about creatures by the names they have now
		}
		ed.Events++
		if e.Severity == tank.SevBad {
			ed.Trouble++
		}
		it := item(e, nick)
		switch e.Kind {
		case tank.KindMolted, tank.KindHatched, tank.KindVanished, tank.KindReturned, tank.KindReborn:
			ed.Changes = append(ed.Changes, it)
		case "birthday":
			ed.Birthdays = append(ed.Birthdays, it)
		case "diagnosed", "cured":
			if !ed.Today {
				ed.Clinic = append(ed.Clinic, it) // back issues report the day's notes
			}
		}
		switch e.Kind {
		case tank.KindDied, tank.KindOverate:
			deaths = append(deaths, e)
		case tank.KindMolted:
			molts = append(molts, e)
		case tank.KindHatched:
			births = append(births, e)
		case "diagnosed":
			diagnosed = append(diagnosed, e)
		case "cured":
			cured = append(cured, e)
		}
		if e.Kind == "birthday" || e.Kind == "diagnosed" || e.Kind == "cured" {
			continue // they have their own columns
		}
		if e.Time.In(loc).Hour() < morning {
			ed.Overnight = append(ed.Overnight, it)
		} else {
			ed.Daytime = append(ed.Daytime, it)
		}
	}
	ed.Overnight = trim(ed.Overnight)
	ed.Daytime = trim(ed.Daytime)
	if ed.Today {
		for _, d := range in.Clinic {
			ed.Clinic = append(ed.Clinic, Item{
				Time: d.Since, Key: d.Key, Nickname: d.Nickname, Kind: "diagnosed", Severity: d.Severity,
				Title: d.Title, Detail: d.Summary,
			})
		}
	}
	ed.Records = records(in.Days, ed.Date, nick)
	ed.Clarity = clarity(in.Moods)
	ed.Featured = featured(in.Fish, ed.Date, in.Bio)
	ed.Headline, ed.Dek = headline(ed, deaths, molts, births, diagnosed, in.Clinic)
	ed.Lead = lead(ed, loc, deaths, molts, diagnosed, cured)
	return ed
}

func masthead(tankName string) string {
	n := strings.TrimSpace(tankName)
	if n == "" || strings.EqualFold(n, "tidepool") {
		return "The Tidepool Times"
	}
	n = strings.TrimPrefix(n, "The ")
	return "The " + n + " Times"
}

func nicknames(fish []tank.Fish) map[string]string {
	m := make(map[string]string, len(fish))
	for _, f := range fish {
		m[f.Key] = f.Nickname
	}
	return m
}

func item(e tank.Entry, nick map[string]string) Item {
	n := e.Nickname
	if cur, ok := nick[e.Key]; ok && cur != "" {
		n = cur
	}
	return Item{Time: e.Time, Key: e.Key, Nickname: n, Kind: e.Kind, Severity: e.Severity, Title: e.Title, Detail: e.Detail}
}

// trim keeps the most newsworthy items, in time order: trouble first,
// then hiccups, then good news.
func trim(items []Item) []Item {
	if len(items) <= MaxItems {
		return items
	}
	rank := map[string]int{tank.SevBad: 3, tank.SevWarn: 2, tank.SevGood: 1}
	idx := make([]int, len(items))
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(a, b int) bool { return rank[items[idx[a]].Severity] > rank[items[idx[b]].Severity] })
	keep := idx[:MaxItems]
	sort.Ints(keep)
	out := make([]Item, 0, MaxItems)
	for _, i := range keep {
		out = append(out, items[i])
	}
	return out
}

func records(days map[string][]store.Day, date string, nick map[string]string) []Record {
	type row struct {
		key string
		d   store.Day
	}
	var rows []row
	for k, ds := range days {
		for _, d := range ds {
			if d.Day == date && d.UpMin > 0 {
				rows = append(rows, row{k, d})
			}
		}
	}
	if len(rows) == 0 {
		return []Record{}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].key < rows[j].key })
	name := func(k string) string {
		if n := nick[k]; n != "" {
			return n
		}
		return k
	}
	best := func(score func(store.Day) float64) row {
		b := rows[0]
		for _, r := range rows[1:] {
			if score(r.d) > score(b.d) {
				b = r
			}
		}
		return b
	}
	out := []Record{}
	busy := best(func(d store.Day) float64 { return d.CPUAvg })
	out = append(out, Record{"Busiest", busy.key, name(busy.key), fmt.Sprintf("%s of a core on average", pct(busy.d.CPUAvg))})
	peak := best(func(d store.Day) float64 { return d.CPUPeak })
	if peak.key != busy.key {
		out = append(out, Record{"Biggest burst", peak.key, name(peak.key), fmt.Sprintf("peaked at %s", pct(peak.d.CPUPeak))})
	}
	hungry := best(func(d store.Day) float64 { return float64(d.MemPeak) })
	out = append(out, Record{"Hungriest", hungry.key, name(hungry.key), "up to " + keeper.Bytes(hungry.d.MemPeak)})
	if worst := best(func(d store.Day) float64 { return float64(d.Incidents) }); worst.d.Incidents > 0 {
		out = append(out, Record{"Most eventful", worst.key, name(worst.key), plural(worst.d.Incidents, "incident")})
	}
	return out
}

func clarity(ms []store.MoodPoint) Clarity {
	c := Clarity{Points: ms}
	if c.Points == nil {
		c.Points = []store.MoodPoint{}
	}
	if len(ms) == 0 {
		return c
	}
	c.Min, c.Max = 101, -1
	sum := 0
	for _, m := range ms {
		c.Min = min(c.Min, m.Score)
		c.Max = max(c.Max, m.Score)
		sum += m.Score
	}
	c.Avg = int(float64(sum)/float64(len(ms)) + 0.5)
	return c
}

// featured picks the creature of the day: stable for a date, and a
// different one most days.
func featured(fish []tank.Fish, date string, traits func(string) []bio.Trait) *Featured {
	var pool []tank.Fish
	for _, f := range fish {
		if f.State == "running" {
			pool = append(pool, f)
		}
	}
	if len(pool) == 0 {
		pool = fish
	}
	if len(pool) == 0 {
		return nil
	}
	sort.Slice(pool, func(i, j int) bool { return pool[i].Key < pool[j].Key })
	h := fnv.New32a()
	h.Write([]byte("featured:" + date))
	f := pool[h.Sum32()%uint32(len(pool))]
	ft := &Featured{
		Key: f.Key, Nickname: f.Nickname, Name: f.Name, Species: f.Species, Variant: f.Variant,
		Hue: f.Hue, Pattern: f.Pattern, Tone: f.Tone, Role: tank.Role[f.Species], Since: f.FirstSeen,
		Traits: []bio.Trait{},
	}
	if traits != nil {
		ft.Traits = traits(f.Key)
	}
	ft.Blurb = blurb(f, ft.Traits)
	return ft
}

func blurb(f tank.Fish, traits []bio.Trait) string {
	var b strings.Builder
	job := jobs[f.Species]
	if job == "" {
		job = "creature"
	}
	fmt.Fprintf(&b, "%s is the tank's %s (%s).", f.Nickname, job, f.Name)
	if !f.FirstSeen.IsZero() {
		fmt.Fprintf(&b, " It moved in on %s.", f.FirstSeen.Format("January 2, 2006"))
	}
	if len(traits) > 0 {
		names := make([]string, len(traits))
		for i, t := range traits {
			names[i] = strings.ToLower(t.Name)
		}
		fmt.Fprintf(&b, " Friends describe it as %s.", andList(names))
	}
	if f.State == "running" && f.MemBytes > 0 {
		fmt.Fprintf(&b, " Today it's using %s of memory and %s of a core.", keeper.Bytes(f.MemBytes), pct(f.CPU))
	}
	return b.String()
}

var jobs = map[string]string{
	tank.SpeciesFish: "one of the apps", tank.SpeciesAngelfish: "media star", tank.SpeciesCrab: "database",
	tank.SpeciesJellyfish: "network plumber", tank.SpeciesOctopus: "home automation hub", tank.SpeciesPuffer: "lookout",
	tank.SpeciesSeahorse: "resident AI", tank.SpeciesTurtle: "archivist",
}

func headline(ed Edition, deaths, molts, births, diagnosed []tank.Entry, clinic []keeper.Diagnosis) (string, string) {
	dek := fmt.Sprintf("%s, %s.", plural(ed.Events, "event"), plural(ed.Trouble, "bit of trouble", "bits of trouble"))
	if ed.Events == 0 {
		dek = "Nothing to report. The water was still."
	}
	if ed.Clarity.Avg > 0 {
		dek += fmt.Sprintf(" Water clarity averaged %d.", ed.Clarity.Avg)
	}
	if ed.Today {
		dek = "So far today: " + strings.ToLower(dek[:1]) + dek[1:]
	}
	who := func(es []tank.Entry) []string {
		seen := map[string]bool{}
		var out []string
		for _, e := range es {
			if !seen[e.Key] {
				seen[e.Key] = true
				out = append(out, e.Nickname)
			}
		}
		return out
	}
	switch d := who(deaths); {
	case len(d) == 1:
		return d[0] + " goes belly-up", dek
	case len(d) > 1:
		return capFirst(fmt.Sprintf("%s creatures go belly-up", count(len(d)))), dek
	}
	for _, e := range diagnosed {
		if e.Severity == tank.SevBad {
			return "Dr. Tidepool is worried about " + e.Nickname, dek
		}
	}
	switch m := who(molts); {
	case len(m) >= 3:
		return fmt.Sprintf("Molting season: %s creatures update", count(len(m))), dek
	case len(m) == 2:
		return m[0] + " and " + m[1] + " get new scales", dek
	case len(m) == 1:
		return m[0] + " gets new scales", dek
	}
	if len(ed.Birthdays) > 0 {
		return "Happy anniversary, " + ed.Birthdays[0].Nickname + "!", dek
	}
	if b := who(births); len(b) > 0 {
		return "Welcome to the reef, " + b[0], dek
	}
	if ed.Trouble > 0 {
		return "A few ripples on the reef", dek
	}
	return "All quiet on the reef", dek
}

func lead(ed Edition, loc *time.Location, deaths, molts, diagnosed, cured []tank.Entry) string {
	var parts []string
	when := "On " + strings.SplitN(ed.Dateline, ",", 2)[0]
	if ed.Today {
		when = "So far today"
	}
	switch {
	case ed.Events == 0:
		parts = append(parts, when+", nothing happened at all: not a restart, not an update. The fish just swam.")
	case ed.Trouble == 0:
		parts = append(parts, fmt.Sprintf("%s the reef logged %s, none of them trouble.", when, plural(ed.Events, "event")))
	default:
		parts = append(parts, fmt.Sprintf("%s the reef logged %s, and %s of them meant trouble.", when, plural(ed.Events, "event"), count(ed.Trouble)))
	}
	if n := len(ed.Overnight); n > 0 {
		parts = append(parts, fmt.Sprintf("%s happened before 8 am.", capFirst(plural(n, "thing"))))
	}
	// Every creature that went belly-up, each with when it first did.
	var fell []string
	seen := map[string]bool{}
	for _, d := range deaths {
		if !seen[d.Key] {
			seen[d.Key] = true
			verb := ""
			if len(fell) == 0 {
				verb = " went belly-up"
			}
			fell = append(fell, fmt.Sprintf("%s%s at %s", d.Nickname, verb, d.Time.In(loc).Format("15:04")))
		}
	}
	if len(fell) > 0 {
		parts = append(parts, andList(fell)+".") // "A went belly-up at 09:00 and B at 10:00."
	}
	if len(molts) > 0 {
		parts = append(parts, fmt.Sprintf("%s changed into new scales.", andList(names(molts))))
	}
	if len(diagnosed) > 0 {
		parts = append(parts, fmt.Sprintf("Dr. Tidepool wrote %s.", plural(len(diagnosed), "new note")))
	}
	if len(cured) > 0 {
		parts = append(parts, fmt.Sprintf("%s got a clean bill of health.", andList(names(cured))))
	}
	if ed.Clarity.Avg > 0 {
		parts = append(parts, fmt.Sprintf("The water was %s, between %d and %d.", clarityWord(ed.Clarity.Avg), ed.Clarity.Min, ed.Clarity.Max))
	}
	return strings.Join(parts, " ")
}

func names(es []tank.Entry) []string {
	seen := map[string]bool{}
	var out []string
	for _, e := range es {
		if !seen[e.Key] {
			seen[e.Key] = true
			out = append(out, e.Nickname)
		}
	}
	return out
}

func clarityWord(avg int) string {
	switch {
	case avg >= 90:
		return "crystal clear"
	case avg >= 75:
		return "mostly clear"
	case avg >= 55:
		return "a little murky"
	default:
		return "murky"
	}
}

func andList(xs []string) string {
	switch len(xs) {
	case 0:
		return ""
	case 1:
		return xs[0]
	case 2:
		return xs[0] + " and " + xs[1]
	}
	return strings.Join(xs[:len(xs)-1], ", ") + " and " + xs[len(xs)-1]
}

var words = []string{"no", "one", "two", "three", "four", "five", "six", "seven", "eight", "nine", "ten"}

func count(n int) string {
	if n >= 0 && n < len(words) {
		return words[n]
	}
	return fmt.Sprint(n)
}

func plural(n int, one string, many ...string) string {
	if n == 1 {
		return "one " + one
	}
	m := one + "s"
	if len(many) > 0 {
		m = many[0]
	}
	return count(n) + " " + m
}

func capFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func pct(v float64) string {
	if v < 10 {
		return fmt.Sprintf("%.1f%%", v)
	}
	return fmt.Sprintf("%.0f%%", v)
}

// NextAt is the next time at hh:mm local after now.
func NextAt(now time.Time, hh, mm int) time.Time {
	t := time.Date(now.Year(), now.Month(), now.Day(), hh, mm, 0, 0, now.Location())
	if !t.After(now) {
		t = t.AddDate(0, 0, 1)
	}
	return t
}

// ParseClock reads "08:00" or "7:30".
func ParseClock(s string) (hh, mm int, err error) {
	t, err := time.Parse("15:04", strings.TrimSpace(s))
	if err != nil {
		return 0, 0, fmt.Errorf("want HH:MM, like 08:00: %w", err)
	}
	return t.Hour(), t.Minute(), nil
}
