// Package ask answers plain-English questions about the tank ("what happened
// last night?", "who restarted the most this week?", "is plex ok?") from
// what Tidepool already knows: the snapshot, the journal, the daily rollups
// and the clinic. It is a small deterministic parser, not a language model:
// the same question over the same data always gets the same answer, and it
// never reaches outside the process.
package ask

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/MattHbrook/Tidepool/internal/keeper"
	"github.com/MattHbrook/Tidepool/internal/store"
	"github.com/MattHbrook/Tidepool/internal/tank"
)

// MaxQuestion is the longest question worth reading.
const MaxQuestion = 200

// MaxLines caps the list under an answer.
const MaxLines = 12

// Examples are offered as chips and when a question isn't understood.
var Examples = []string{
	"What happened last night?",
	"Who restarted the most this week?",
	"Who's using the most memory?",
	"Is anything wrong?",
	"What updated this week?",
	"Who's been here longest?",
}

// World is what the answers are drawn from.
type World struct {
	Now     time.Time
	Loc     *time.Location
	Fish    []tank.Fish
	Journal []tank.Entry           // the last month or so, any order
	Days    map[string][]store.Day // daily rollups by key
	Clinic  []keeper.Diagnosis
	Since   time.Time // how far back Journal and Days go; zero = all of it
}

// Line is one row under an answer.
type Line struct {
	Key      string    `json:"key,omitempty"`
	Text     string    `json:"text"`
	Detail   string    `json:"detail,omitempty"`
	Time     time.Time `json:"time,omitzero"`
	Severity string    `json:"severity,omitempty"`
}

// Answer is the reply to one question.
type Answer struct {
	Question string   `json:"question"`
	Intent   string   `json:"intent"`
	Text     string   `json:"text"`
	Lines    []Line   `json:"lines,omitempty"`
	Fish     []string `json:"fish,omitempty"` // creatures to highlight in the tank
	Suggest  []string `json:"suggest,omitempty"`
}

// Intents, as reported in Answer.Intent.
const (
	IntentHelp      = "help"
	IntentStatus    = "status"
	IntentLast      = "last"
	IntentIncidents = "incidents"
	IntentMemory    = "memory"
	IntentCPU       = "cpu"
	IntentNetwork   = "network"
	IntentCondition = "condition"
	IntentClinic    = "clinic"
	IntentUpdates   = "updates"
	IntentArrivals  = "arrivals"
	IntentAge       = "age"
	IntentCount     = "count"
	IntentEvents    = "events"
	IntentUnknown   = "unknown"
)

type period struct {
	from, to time.Time
	label    string // "last night", "this week"…
	set      bool   // the question named it
	days     bool   // whole days: rollups make sense
}

type query struct {
	raw  string
	text string // normalised, padded with spaces: " who is using the most memory "
	w    World
	per  period
	fish []tank.Fish // creatures the question names, best match first
	// group is set when the question names a compose project ("immich")
	// rather than one creature: its members are in groupFish.
	group     string
	groupFish []tank.Fish
}

// Ask answers q.
func Ask(q string, w World) Answer {
	if w.Loc == nil {
		w.Loc = time.Local
	}
	w.Now = w.Now.In(w.Loc)
	q = strings.TrimSpace(q)
	if utf8.RuneCountInString(q) > MaxQuestion {
		q = string([]rune(q)[:MaxQuestion])
	}
	qq := &query{raw: q, text: " " + normalise(q) + " ", w: w}
	qq.per = parsePeriod(qq.text, w.Now)
	// Don't claim to know further back than the history handed in.
	if !w.Since.IsZero() && qq.per.set && qq.per.from.Before(w.Since) {
		qq.per.from = w.Since
		if qq.per.label == "ever" {
			qq.per.label = "in the last month"
		}
	}
	qq.fish = qq.named()
	a := qq.answer()
	a.Question = q
	if len(a.Lines) > MaxLines {
		a.Lines = a.Lines[:MaxLines]
	}
	return a
}

var (
	punct  = regexp.MustCompile(`[^a-z0-9_.\- ]+`)
	spaces = regexp.MustCompile(`\s+`)
)

func normalise(s string) string {
	s = strings.ToLower(s)
	s = strings.NewReplacer("’", "'", "‘", "'").Replace(s)
	for _, c := range [][2]string{
		{"who's", "who is"}, {"what's", "what is"}, {"how's", "how is"}, {"where's", "where is"},
		{"isn't", "is not"}, {"aren't", "are not"}, {"didn't", "did not"}, {"doesn't", "does not"},
		{"wasn't", "was not"}, {"i'm", "i am"},
	} {
		s = strings.ReplaceAll(s, c[0], c[1])
	}
	s = strings.ReplaceAll(s, "'s", "")
	s = punct.ReplaceAllString(s, " ")
	// Trailing dots and dashes are punctuation, not part of a name.
	words := strings.Fields(s)
	for i, wd := range words {
		words[i] = strings.Trim(wd, ".-")
	}
	return spaces.ReplaceAllString(strings.Join(words, " "), " ")
}

// has reports whether any of the phrases appears as whole words.
func (q *query) has(phrases ...string) bool {
	for _, p := range phrases {
		if strings.Contains(q.text, " "+p+" ") {
			return true
		}
	}
	return false
}

// hasPrefix reports whether any word starts with one of the stems.
func (q *query) hasStem(stems ...string) bool {
	for _, s := range stems {
		if strings.Contains(q.text, " "+s) {
			return true
		}
	}
	return false
}

var nDays = regexp.MustCompile(` (?:last |past )?(\d{1,2}) days? `)

func parsePeriod(text string, now time.Time) period {
	loc := now.Location()
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	at := func(day time.Time, h int) time.Time {
		return time.Date(day.Year(), day.Month(), day.Day(), h, 0, 0, 0, loc)
	}
	minT := func(a, b time.Time) time.Time {
		if a.Before(b) {
			return a
		}
		return b
	}
	has := func(ps ...string) bool {
		for _, p := range ps {
			if strings.Contains(text, " "+p+" ") {
				return true
			}
		}
		return false
	}
	switch {
	case has("last night", "overnight", "over night", "while i slept", "while i was asleep", "while i was sleeping", "tonight"):
		from := at(midnight.AddDate(0, 0, -1), 20)
		if now.Hour() >= 20 { // tonight, so far
			from = at(midnight, 20)
		}
		return period{from: from, to: minT(now, from.Add(12*time.Hour)), label: "last night", set: true}
	case has("this morning"):
		return period{from: midnight, to: minT(now, at(midnight, 12)), label: "this morning", set: true}
	case has("yesterday"):
		return period{from: midnight.AddDate(0, 0, -1), to: midnight, label: "yesterday", set: true, days: true}
	case has("today", "so far"):
		return period{from: midnight, to: now, label: "today", set: true, days: true}
	case has("last hour", "past hour", "an hour", "the hour"):
		return period{from: now.Add(-time.Hour), to: now, label: "in the last hour", set: true}
	case has("24 hours", "24h", "a day", "last day", "past day"):
		return period{from: now.Add(-24 * time.Hour), to: now, label: "in the last 24 hours", set: true}
	case has("this month", "past month", "last month", "a month", "30 days"):
		return period{from: midnight.AddDate(0, 0, -29), to: now, label: "this month", set: true, days: true}
	case has("this week", "past week", "last week", "a week", "the week", "7 days", "seven days"):
		return period{from: midnight.AddDate(0, 0, -6), to: now, label: "this week", set: true, days: true}
	case has("ever", "all time", "of all time"):
		return period{from: time.Time{}, to: now, label: "ever", set: true, days: true}
	}
	if m := nDays.FindStringSubmatch(text); m != nil {
		n, _ := strconv.Atoi(m[1])
		if n >= 1 && n <= 31 {
			return period{from: midnight.AddDate(0, 0, 1-n), to: now, label: fmt.Sprintf("in the last %d days", n), set: true, days: true}
		}
	}
	return period{}
}

// orDefault fills in the period a question didn't name.
func (q *query) orDefault(kind string) period {
	if q.per.set {
		return q.per
	}
	now := q.w.Now
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	switch kind {
	case "week":
		return period{from: midnight.AddDate(0, 0, -6), to: now, label: "this week", days: true}
	case "today":
		return period{from: midnight, to: now, label: "today", days: true}
	}
	return period{from: now.Add(-24 * time.Hour), to: now, label: "in the last 24 hours"}
}

// named finds the creatures a question mentions by name, nickname or
// service, longest match first.
func (q *query) named() []tank.Fish {
	type hit struct {
		f         tank.Fish
		n         int
		byProject bool
	}
	squashed := q.squashedPhrases()
	var hits []hit
	spaced := strings.NewReplacer("-", " ", "_", " ", ".", " ")
	try := func(n string, best *int) bool {
		n = normalise(n)
		if len(n) < 2 || stop[n] {
			return false
		}
		score := 0
		if strings.Contains(q.text, " "+n+" ") {
			score = len(n)
		} else if sq := squash(n); len(sq) >= 4 && squashed[sq] {
			// "home assistant" for homeassistant, "uptimekuma" for uptime-kuma
			score = len(sq)
		}
		if score > *best {
			*best = score
			return true
		}
		return false
	}
	for _, f := range q.w.Fish {
		best, byProject := 0, false
		for _, n := range []string{f.Key, f.Name, f.Nickname, f.Service, spaced.Replace(f.Name), spaced.Replace(f.Service)} {
			try(n, &best)
		}
		if f.Project != "" {
			for _, n := range []string{f.Project, spaced.Replace(f.Project)} {
				if try(n, &best) {
					byProject = true
				}
			}
		}
		if best > 0 {
			hits = append(hits, hit{f, best, byProject})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].n > hits[j].n })
	out := make([]tank.Fish, len(hits))
	for i, h := range hits {
		out[i] = h.f
	}
	// A project name that matched best, shared by several creatures: the
	// question is about the whole stack.
	if len(hits) > 0 && hits[0].byProject {
		proj := hits[0].f.Project
		var members []tank.Fish
		for _, f := range q.w.Fish {
			if f.Project == proj {
				members = append(members, f)
			}
		}
		if len(members) > 1 {
			q.group, q.groupFish = proj, members
		}
	}
	return out
}

// squashedPhrases joins every run of one to three words of the question
// without spaces, so a name written with or without spaces still matches.
func (q *query) squashedPhrases() map[string]bool {
	words := strings.Fields(q.text)
	out := map[string]bool{}
	for i := range words {
		var b strings.Builder
		for j := i; j < len(words) && j < i+3; j++ {
			b.WriteString(squash(words[j]))
			out[b.String()] = true
		}
	}
	return out
}

func squash(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, strings.ToLower(s))
}

// stop words never count as a creature's name, even if a container is
// called that.
var stop = map[string]bool{
	"who": true, "what": true, "is": true, "the": true, "most": true, "it": true, "ok": true,
	"up": true, "down": true, "all": true, "any": true, "tank": true, "today": true, "app": true,
	"web": true, "new": true, "last": true, "week": true, "night": true, "memory": true,
	"cpu": true, "how": true, "when": true, "did": true,
}

func (q *query) answer() Answer {
	switch {
	case strings.Trim(q.text, " ") == "" || q.has("help", "what can i ask", "what can you do", "examples"):
		return Answer{Intent: IntentHelp, Text: "Ask me about the tank in plain words. Name a creature to ask about it, and add a time like \"last night\" or \"this week\".", Suggest: Examples}
	case len(q.fish) > 0 && q.hasStem("restart", "die", "died", "crash", "update", "upgrade", "molt", "fell", "fall", "stop", "start", "woke", "wake", "hatch", "arriv") && q.has("when", "last", "latest", "recently", "how long since", "how long ago"):
		return q.last(q.fish[0])
	case len(q.fish) > 0 && q.hasStem("restart", "crash", "die", "died", "incident", "trouble") && q.has("how many", "how often", "count"):
		return q.incidents(q.fish[0].Key)
	case q.group != "" && !q.has("most", "who", "which", "top", "everyone", "all"):
		return q.groupStatus()
	case len(q.fish) > 0 && !q.has("most", "who", "which", "top", "everyone", "all"):
		return q.status(q.fish[0])
	case q.hasStem("restart", "crash", "die", "died", "incident", "trouble", "unstable", "flak", "fell over", "fall over") && q.has("most", "who", "which", "top", "how many", "count", "anyone", "anybody", "any", "many", "everyone", "list"):
		return q.incidents("")
	case q.hasStem("memory", "ram", "hungr", "biggest", "heaviest", "heavy", "eating", "fat", "glutton"):
		return q.memory()
	case q.hasStem("cpu", "busiest", "busy", "hardest", "working", "load", "processor", "hot"):
		return q.cpu()
	case q.hasStem("network", "traffic", "bandwidth", "chatt", "download", "upload", "talk"):
		return q.network()
	case q.hasStem("sick", "unhealthy", "unwell", "ill", "fever"):
		return q.condition("sick")
	case q.hasStem("frantic", "looping", "restarting", "crashloop", "boot loop", "bootloop"):
		return q.condition("frantic")
	case q.hasStem("paused", "frozen", "freeze"):
		return q.condition("frozen")
	case q.has("down", "dead", "stopped", "not running", "offline", "broken", "ghost", "ghosts", "crashed", "sleeping", "asleep", "exited", "off"):
		return q.condition("down")
	case q.hasStem("wrong", "problem", "issue", "doctor", "diagnos", "worr", "attention", "clinic", "concern", "fix") || q.has("all good", "everything ok", "everything okay", "everyone ok", "everyone okay", "anything bad", "ok", "okay", "healthy", "fine"):
		return q.clinic()
	case q.hasStem("updat", "upgrad", "molt", "new version", "new image", "new scales"):
		return q.updates()
	case q.hasStem("hatch", "arriv", "added", "joined", "appeared", "new creature", "new container", "newcomer") || q.has("new", "what is new"):
		return q.arrivals()
	case q.hasStem("oldest", "longest", "elder", "uptime", "newest", "youngest"):
		return q.age()
	case q.has("how many", "count", "number of"):
		return q.count()
	case q.hasStem("happen", "going on", "event", "news", "miss", "summary", "recap", "what is up", "anything") || q.per.set:
		return q.events()
	}
	if q.has("nas", "server", "homelab", "home lab", "everything", "overall", "reef", "box", "host", "everyone") || strings.Trim(q.text, " ") == "how is the tank" {
		return q.overview()
	}
	return Answer{Intent: IntentUnknown, Text: "I didn't catch that. I know about restarts, memory, CPU, the clinic, updates, newcomers and what happened when. Try one of these:", Suggest: Examples}
}

// ---------- answers ----------

func (q *query) events() Answer {
	p := q.orDefault("today")
	es := q.between(p, nil)
	a := Answer{Intent: IntentEvents}
	if len(es) == 0 {
		a.Text = fmt.Sprintf("Nothing happened %s. A quiet reef.", p.text())
		return a
	}
	trouble := 0
	var worst []tank.Entry
	for _, e := range es {
		if e.Severity == tank.SevBad {
			trouble++
			worst = append(worst, e)
		}
	}
	a.Text = fmt.Sprintf("%s the tank logged %s", capFirst(p.text()), plural(len(es), "event"))
	switch {
	case trouble == 0:
		a.Text += ", none of them trouble."
	case trouble == 1:
		a.Text += fmt.Sprintf(", one of them trouble: %s at %s.", strings.TrimSuffix(worst[0].Title, "."), q.clock(worst[0].Time))
	default:
		a.Text += fmt.Sprintf(", %s of them trouble.", count(trouble))
	}
	a.Lines, a.Fish = q.entryLines(newsworthy(es, MaxLines))
	return a
}

// incidents counts restarts, crashes and OOMs per creature (or for one).
func (q *query) incidents(only string) Answer {
	p := q.orDefault("week")
	var es []tank.Entry
	for _, e := range q.between(p, store.IncidentKinds) {
		if only == "" || e.Key == only {
			es = append(es, e)
		}
	}
	a := Answer{Intent: IntentIncidents}
	if only != "" {
		name := q.nick(only, only)
		a.Fish = []string{only}
		if len(es) == 0 {
			a.Text = fmt.Sprintf("%s didn't restart, crash or run out of memory %s.", name, p.text())
			return a
		}
		a.Text = fmt.Sprintf("%s had trouble %s %s, most recently %s at %s.", name, times(len(es)), p.text(), q.when(es[len(es)-1].Time), q.clock(es[len(es)-1].Time))
		a.Lines, _ = q.entryLines(latestFirst(es))
		return a
	}
	if len(es) == 0 {
		a.Text = fmt.Sprintf("Nobody restarted, crashed or ran out of memory %s.", p.text())
		return a
	}
	n := map[string]int{}
	nick := map[string]string{}
	lastAt := map[string]time.Time{}
	for _, e := range es {
		n[e.Key]++
		nick[e.Key] = q.nick(e.Key, e.Nickname)
		if e.Time.After(lastAt[e.Key]) {
			lastAt[e.Key] = e.Time
		}
	}
	keys := sortedKeys(n, func(a, b string) bool { return n[a] > n[b] || n[a] == n[b] && nick[a] < nick[b] })
	top := keys[0]
	a.Text = fmt.Sprintf("%s had the most trouble %s: %s.", nick[top], p.text(), times(n[top]))
	if len(keys) > 1 && n[keys[1]] == n[top] {
		a.Text = fmt.Sprintf("%s and %s tied for the most trouble %s: %s each.", nick[top], nick[keys[1]], p.text(), times(n[top]))
	}
	for _, k := range keys {
		a.Lines = append(a.Lines, Line{Key: k, Text: nick[k], Detail: fmt.Sprintf("%s, last %s", times(n[k]), q.when(lastAt[k])), Severity: sevFor(n[k])})
		a.Fish = append(a.Fish, k)
	}
	return a
}

func (q *query) memory() Answer {
	a := Answer{Intent: IntentMemory}
	if q.hasStem("limit", "cap") {
		return q.limits()
	}
	if q.per.set && q.per.days {
		peak := map[string]uint64{}
		for k, ds := range q.w.Days {
			for _, d := range ds {
				if q.inDays(d.Day) && d.MemPeak > peak[k] {
					peak[k] = d.MemPeak
				}
			}
		}
		if len(peak) > 0 {
			keys := sortedKeys(peak, func(a, b string) bool { return peak[a] > peak[b] || peak[a] == peak[b] && a < b })
			top := keys[0]
			a.Text = fmt.Sprintf("%s ate the most %s, peaking at %s.", q.nick(top, top), q.per.text(), keeper.Bytes(peak[top]))
			for _, k := range keys[:min(5, len(keys))] {
				a.Lines = append(a.Lines, Line{Key: k, Text: q.nick(k, k), Detail: "peaked at " + keeper.Bytes(peak[k])})
				a.Fish = append(a.Fish, k)
			}
			return a
		}
	}
	run := q.running()
	if len(run) == 0 {
		a.Text = "Nobody is running, so nobody is eating."
		return a
	}
	sort.SliceStable(run, func(i, j int) bool { return run[i].MemBytes > run[j].MemBytes })
	var total uint64
	for _, f := range run {
		total += f.MemBytes
	}
	top := run[0]
	a.Text = fmt.Sprintf("%s is the hungriest right now, using %s", top.Nickname, keeper.Bytes(top.MemBytes))
	if top.MemCap > 0 {
		a.Text += fmt.Sprintf(" of its %s limit", keeper.Bytes(top.MemCap))
	}
	a.Text += fmt.Sprintf(". The whole tank is using %s.", keeper.Bytes(total))
	for _, f := range run[:min(5, len(run))] {
		d := keeper.Bytes(f.MemBytes)
		if f.MemCap > 0 {
			d += fmt.Sprintf(" (%d%% of its limit)", f.MemBytes*100/f.MemCap)
		}
		a.Lines = append(a.Lines, Line{Key: f.Key, Text: f.Nickname, Detail: d})
		a.Fish = append(a.Fish, f.Key)
	}
	return a
}

// limits answers "who is near its memory limit?" and "who has no limit?".
func (q *query) limits() Answer {
	a := Answer{Intent: IntentMemory}
	run := q.running()
	if q.has("no", "without", "unlimited", "missing") {
		var none []tank.Fish
		for _, f := range run {
			if f.MemCap == 0 {
				none = append(none, f)
			}
		}
		sort.SliceStable(none, func(i, j int) bool { return none[i].MemBytes > none[j].MemBytes })
		if len(none) == 0 {
			a.Text = "Every running creature has a memory limit."
			return a
		}
		a.Text = fmt.Sprintf("%s no memory limit, so %s could eat the whole host.", capFirst(hasHave(len(none))), itThey(len(none)))
		for _, f := range none {
			a.Lines = append(a.Lines, Line{Key: f.Key, Text: f.Nickname, Detail: "using " + keeper.Bytes(f.MemBytes)})
			a.Fish = append(a.Fish, f.Key)
		}
		return a
	}
	var capped []tank.Fish
	for _, f := range run {
		if f.MemCap > 0 {
			capped = append(capped, f)
		}
	}
	if len(capped) == 0 {
		a.Text = "Nobody running has a memory limit, so nobody can hit one."
		return a
	}
	share := func(f tank.Fish) float64 { return float64(f.MemBytes) / float64(f.MemCap) }
	sort.SliceStable(capped, func(i, j int) bool { return share(capped[i]) > share(capped[j]) })
	top := capped[0]
	a.Text = fmt.Sprintf("%s is closest to its limit: %s of %s (%.0f%%).", top.Nickname, keeper.Bytes(top.MemBytes), keeper.Bytes(top.MemCap), share(top)*100)
	if share(top) < 0.5 {
		a.Text += " Nobody is anywhere near theirs."
	}
	for _, f := range capped[:min(5, len(capped))] {
		l := Line{Key: f.Key, Text: f.Nickname, Detail: fmt.Sprintf("%s of %s (%.0f%%)", keeper.Bytes(f.MemBytes), keeper.Bytes(f.MemCap), share(f)*100)}
		if share(f) >= 0.9 {
			l.Severity = tank.SevWarn
		}
		a.Lines = append(a.Lines, l)
		a.Fish = append(a.Fish, f.Key)
	}
	return a
}

// groupStatus answers about a whole compose project ("how is immich?").
func (q *query) groupStatus() Answer {
	a := Answer{Intent: IntentStatus}
	fs := append([]tank.Fish(nil), q.groupFish...)
	sort.SliceStable(fs, func(i, j int) bool { return fs[i].MemBytes > fs[j].MemBytes })
	var mem uint64
	var cpu float64
	running, trouble := 0, 0
	for _, f := range fs {
		if f.State == "running" {
			running++
			mem += f.MemBytes
			cpu += f.CPU
		}
		if f.Condition == tank.CondGhost || f.Condition == tank.CondSick || f.Condition == tank.CondFrantic {
			trouble++
		}
	}
	notes := 0
	for _, d := range q.w.Clinic {
		for _, f := range fs {
			if d.Key == f.Key {
				notes++
			}
		}
	}
	a.Text = fmt.Sprintf("%s is %s, %d running", capFirst(q.group), plural(len(fs), "creature"), running)
	switch {
	case trouble > 0:
		a.Text += fmt.Sprintf(", %s in trouble", count(trouble))
	case running == len(fs):
		a.Text += ", all of them fine"
	}
	a.Text += fmt.Sprintf(". Together they use %s of a core and %s.", pct(cpu), keeper.Bytes(mem))
	if notes > 0 {
		a.Text += fmt.Sprintf(" Dr. Tidepool has %s about them.", plural(notes, "note"))
	}
	for _, f := range fs {
		d := f.Condition
		if f.State == "running" {
			d += ", " + keeper.Bytes(f.MemBytes)
			if f.MemCap > 0 {
				d += fmt.Sprintf(" of %s", keeper.Bytes(f.MemCap))
			}
		}
		l := Line{Key: f.Key, Text: f.Nickname, Detail: d}
		if f.Condition == tank.CondGhost || f.Condition == tank.CondSick || f.Condition == tank.CondFrantic {
			l.Severity = tank.SevBad
		}
		a.Lines = append(a.Lines, l)
		a.Fish = append(a.Fish, f.Key)
	}
	return a
}

// overview answers "how is the NAS?": counts, trouble and the doctor.
func (q *query) overview() Answer {
	c := q.clinic()
	run := q.running()
	var mem uint64
	for _, f := range run {
		mem += f.MemBytes
	}
	if len(run) == len(q.w.Fish) {
		c.Text = fmt.Sprintf("All %s are running, using %s between them. %s", plural(len(q.w.Fish), "creature"), keeper.Bytes(mem), c.Text)
	} else {
		c.Text = fmt.Sprintf("%d of %d creatures are running, using %s between them. %s", len(run), len(q.w.Fish), keeper.Bytes(mem), c.Text)
	}
	return c
}

func hasHave(n int) string {
	if n == 1 {
		return "one creature has"
	}
	return count(n) + " creatures have"
}

func itThey(n int) string {
	if n == 1 {
		return "it"
	}
	return "any of them"
}

func (q *query) cpu() Answer {
	a := Answer{Intent: IntentCPU}
	if q.per.set && q.per.days {
		sum, n := map[string]float64{}, map[string]int{}
		for k, ds := range q.w.Days {
			for _, d := range ds {
				if q.inDays(d.Day) {
					sum[k] += d.CPUAvg
					n[k]++
				}
			}
		}
		if len(sum) > 0 {
			avg := map[string]float64{}
			for k := range sum {
				avg[k] = sum[k] / float64(n[k])
			}
			keys := sortedKeys(avg, func(a, b string) bool { return avg[a] > avg[b] || avg[a] == avg[b] && a < b })
			top := keys[0]
			a.Text = fmt.Sprintf("%s worked hardest %s, averaging %s of a core.", q.nick(top, top), q.per.text(), pct(avg[top]))
			for _, k := range keys[:min(5, len(keys))] {
				a.Lines = append(a.Lines, Line{Key: k, Text: q.nick(k, k), Detail: pct(avg[k]) + " of a core on average"})
				a.Fish = append(a.Fish, k)
			}
			return a
		}
	}
	run := q.running()
	if len(run) == 0 {
		a.Text = "Nobody is running, so nobody is busy."
		return a
	}
	sort.SliceStable(run, func(i, j int) bool { return run[i].CPU > run[j].CPU })
	top := run[0]
	if top.CPU < 1 {
		a.Text = "Everyone is resting: nobody is using even 1% of a core."
	} else {
		a.Text = fmt.Sprintf("%s is the busiest right now, using %s of a core.", top.Nickname, pct(top.CPU))
	}
	for _, f := range run[:min(5, len(run))] {
		a.Lines = append(a.Lines, Line{Key: f.Key, Text: f.Nickname, Detail: pct(f.CPU) + " of a core"})
		a.Fish = append(a.Fish, f.Key)
	}
	return a
}

func (q *query) network() Answer {
	a := Answer{Intent: IntentNetwork}
	run := q.running()
	sort.SliceStable(run, func(i, j int) bool { return run[i].NetRx+run[i].NetTx > run[j].NetRx+run[j].NetTx })
	if len(run) == 0 || run[0].NetRx+run[0].NetTx < 1024 {
		a.Text = "The water is still: nobody is moving more than a trickle over the network."
		return a
	}
	top := run[0]
	a.Text = fmt.Sprintf("%s is the chattiest right now: %s/s in, %s/s out.", top.Nickname, keeper.Bytes(uint64(top.NetRx)), keeper.Bytes(uint64(top.NetTx)))
	for _, f := range run[:min(5, len(run))] {
		a.Lines = append(a.Lines, Line{Key: f.Key, Text: f.Nickname, Detail: fmt.Sprintf("%s/s in · %s/s out", keeper.Bytes(uint64(f.NetRx)), keeper.Bytes(uint64(f.NetTx)))})
		a.Fish = append(a.Fish, f.Key)
	}
	return a
}

func (q *query) condition(which string) Answer {
	a := Answer{Intent: IntentCondition}
	var hit []tank.Fish
	for _, f := range q.w.Fish {
		switch which {
		case "down":
			if f.State != "running" {
				hit = append(hit, f)
			}
		default:
			if f.Condition == which {
				hit = append(hit, f)
			}
		}
	}
	word := map[string]string{"sick": "sick (a failing healthcheck)", "frantic": "stuck restarting", "frozen": "paused", "down": "not running"}[which]
	if len(hit) == 0 {
		a.Text = fmt.Sprintf("Nobody is %s.", word)
		if which == "down" && len(q.w.Fish) > 0 {
			a.Text = fmt.Sprintf("Everyone is up: all %s creatures are running.", count(len(q.w.Fish)))
			if len(q.w.Fish) == 1 {
				a.Text = "Everyone is up: the only creature is running."
			}
		}
		return a
	}
	sort.SliceStable(hit, func(i, j int) bool {
		gi, gj := hit[i].Condition == tank.CondGhost, hit[j].Condition == tank.CondGhost
		if gi != gj {
			return gi
		}
		return hit[i].Nickname < hit[j].Nickname
	})
	if which == "down" {
		ghosts := 0
		for _, f := range hit {
			if f.Condition == tank.CondGhost {
				ghosts++
			}
		}
		a.Text = fmt.Sprintf("%s not running", capFirst(isAre(len(hit))))
		switch {
		case ghosts == 0:
			a.Text += ", all of them stopped cleanly."
		case ghosts == len(hit):
			a.Text += ", all of them after an error."
		default:
			a.Text += fmt.Sprintf(": %s stopped after an error and %s stopped cleanly.", count(ghosts), count(len(hit)-ghosts))
		}
	} else {
		a.Text = fmt.Sprintf("%s %s.", capFirst(isAre(len(hit))), word)
	}
	for _, f := range hit {
		l := Line{Key: f.Key, Text: f.Nickname, Detail: f.Status}
		if f.Condition == tank.CondGhost || f.Condition == tank.CondSick || f.Condition == tank.CondFrantic {
			l.Severity = tank.SevBad
		}
		a.Lines = append(a.Lines, l)
		a.Fish = append(a.Fish, f.Key)
	}
	return a
}

func (q *query) clinic() Answer {
	a := Answer{Intent: IntentClinic}
	ds := append([]keeper.Diagnosis(nil), q.w.Clinic...)
	sort.SliceStable(ds, func(i, j int) bool { return keeper.Rank(ds[i].Severity) > keeper.Rank(ds[j].Severity) })
	ghosts := 0
	for _, f := range q.w.Fish {
		if f.Condition == tank.CondGhost || f.Condition == tank.CondSick || f.Condition == tank.CondFrantic {
			ghosts++
		}
	}
	switch {
	case len(ds) == 0 && ghosts == 0:
		a.Text = "All good. Everyone who should be running is, and Dr. Tidepool has no notes."
		return a
	case len(ds) == 0:
		a.Text = fmt.Sprintf("Dr. Tidepool has no notes, but %s in trouble right now.", isAre(ghosts))
	default:
		a.Text = fmt.Sprintf("Dr. Tidepool has %s. The worst: %s, %s.", plural(len(ds), "open note"), ds[0].Nickname, lowerFirst(ds[0].Title))
	}
	seen := map[string]bool{}
	for _, d := range ds {
		a.Lines = append(a.Lines, Line{Key: d.Key, Text: d.Nickname + ": " + lowerFirst(d.Title), Detail: d.Summary, Severity: d.Severity})
		if !seen[d.Key] {
			a.Fish = append(a.Fish, d.Key)
			seen[d.Key] = true
		}
	}
	for _, f := range q.w.Fish {
		if !seen[f.Key] && (f.Condition == tank.CondGhost || f.Condition == tank.CondSick || f.Condition == tank.CondFrantic) {
			a.Lines = append(a.Lines, Line{Key: f.Key, Text: f.Nickname + " is " + f.Condition, Detail: f.Status, Severity: tank.SevBad})
			a.Fish = append(a.Fish, f.Key)
			seen[f.Key] = true
		}
	}
	return a
}

func (q *query) updates() Answer {
	p := q.orDefault("week")
	es := q.between(p, []string{tank.KindMolted, tank.KindReborn})
	a := Answer{Intent: IntentUpdates}
	if len(es) == 0 {
		a.Text = fmt.Sprintf("Nobody changed into new scales %s.", p.text())
		return a
	}
	who := map[string]bool{}
	for _, e := range es {
		who[e.Key] = true
	}
	a.Text = fmt.Sprintf("%s %s %s.", capFirst(plural(len(who), "creature")), map[bool]string{true: "got a new image", false: "got new images"}[len(who) == 1], p.text())
	a.Lines, a.Fish = q.entryLines(latestFirst(es))
	return a
}

func (q *query) arrivals() Answer {
	p := q.orDefault("week")
	es := q.between(p, []string{tank.KindHatched, tank.KindReturned, tank.KindVanished, tank.KindMolted})
	a := Answer{Intent: IntentArrivals}
	if len(es) == 0 {
		a.Text = fmt.Sprintf("No arrivals, departures or updates %s.", p.text())
		return a
	}
	n := map[string]int{}
	for _, e := range es {
		n[e.Kind]++
	}
	var parts []string
	if n[tank.KindHatched]+n[tank.KindReturned] > 0 {
		parts = append(parts, plural(n[tank.KindHatched]+n[tank.KindReturned], "arrival"))
	}
	if n[tank.KindVanished] > 0 {
		parts = append(parts, plural(n[tank.KindVanished], "departure"))
	}
	if n[tank.KindMolted] > 0 {
		parts = append(parts, plural(n[tank.KindMolted], "update"))
	}
	a.Text = fmt.Sprintf("%s: %s.", capFirst(p.text()), strings.Join(parts, ", "))
	a.Lines, a.Fish = q.entryLines(latestFirst(es))
	return a
}

func (q *query) age() Answer {
	a := Answer{Intent: IntentAge}
	fish := append([]tank.Fish(nil), q.w.Fish...)
	young := q.hasStem("newest", "youngest")
	if q.hasStem("uptime", "longest running", "running longest", "up longest") {
		fish = q.running()
		sort.SliceStable(fish, func(i, j int) bool { return fish[i].StartedAt.Before(fish[j].StartedAt) })
		if len(fish) == 0 {
			a.Text = "Nobody is running."
			return a
		}
		a.Text = fmt.Sprintf("%s has been up the longest: %s without a break.", fish[0].Nickname, span(q.w.Now.Sub(fish[0].StartedAt)))
		for _, f := range fish[:min(5, len(fish))] {
			a.Lines = append(a.Lines, Line{Key: f.Key, Text: f.Nickname, Detail: "up " + span(q.w.Now.Sub(f.StartedAt))})
			a.Fish = append(a.Fish, f.Key)
		}
		return a
	}
	var known []tank.Fish
	for _, f := range fish {
		if !f.FirstSeen.IsZero() {
			known = append(known, f)
		}
	}
	if len(known) == 0 {
		a.Text = "I haven't been watching long enough to say."
		return a
	}
	sort.SliceStable(known, func(i, j int) bool {
		if young {
			return known[i].FirstSeen.After(known[j].FirstSeen)
		}
		return known[i].FirstSeen.Before(known[j].FirstSeen)
	})
	f := known[0]
	if young {
		a.Text = fmt.Sprintf("%s is the newest, here for %s.", f.Nickname, span(q.w.Now.Sub(f.FirstSeen)))
	} else {
		a.Text = fmt.Sprintf("%s has been in the tank the longest: %s, since %s.", f.Nickname, span(q.w.Now.Sub(f.FirstSeen)), f.FirstSeen.In(q.w.Loc).Format("January 2, 2006"))
	}
	for _, f := range known[:min(5, len(known))] {
		a.Lines = append(a.Lines, Line{Key: f.Key, Text: f.Nickname, Detail: "here " + span(q.w.Now.Sub(f.FirstSeen))})
		a.Fish = append(a.Fish, f.Key)
	}
	return a
}

func (q *query) count() Answer {
	a := Answer{Intent: IntentCount}
	n := map[string]int{}
	for _, f := range q.w.Fish {
		n[f.Condition]++
	}
	run := len(q.running())
	a.Text = fmt.Sprintf("There are %s in the tank, %d running.", plural(len(q.w.Fish), "creature"), run)
	for _, c := range []string{tank.CondThriving, tank.CondBusy, tank.CondHatching, tank.CondSick, tank.CondFrantic, tank.CondFrozen, tank.CondSleeping, tank.CondGhost} {
		if n[c] > 0 {
			l := Line{Text: fmt.Sprintf("%d %s", n[c], c)}
			if c == tank.CondGhost || c == tank.CondSick || c == tank.CondFrantic {
				l.Severity = tank.SevBad
			}
			a.Lines = append(a.Lines, l)
		}
	}
	return a
}

func (q *query) status(f tank.Fish) Answer {
	a := Answer{Intent: IntentStatus, Fish: []string{f.Key}}
	var b strings.Builder
	switch f.State {
	case "running":
		fmt.Fprintf(&b, "%s is %s: ", f.Nickname, f.Condition)
		if !f.StartedAt.IsZero() {
			fmt.Fprintf(&b, "up %s, ", span(q.w.Now.Sub(f.StartedAt)))
		}
		fmt.Fprintf(&b, "using %s of a core and %s", pct(f.CPU), keeper.Bytes(f.MemBytes))
		if f.MemCap > 0 {
			fmt.Fprintf(&b, " of its %s limit", keeper.Bytes(f.MemCap))
		}
		b.WriteString(".")
	default:
		fmt.Fprintf(&b, "%s is %s (%s).", f.Nickname, f.Condition, strings.ToLower(f.Status))
	}
	var notes []keeper.Diagnosis
	for _, d := range q.w.Clinic {
		if d.Key == f.Key {
			notes = append(notes, d)
		}
	}
	sort.SliceStable(notes, func(i, j int) bool { return keeper.Rank(notes[i].Severity) > keeper.Rank(notes[j].Severity) })
	if len(notes) == 0 {
		b.WriteString(" Dr. Tidepool has no notes.")
	} else {
		fmt.Fprintf(&b, " Dr. Tidepool is watching it: %s.", lowerFirst(notes[0].Title))
	}
	week := q.orDefault("week")
	inc := 0
	for _, e := range q.w.Journal {
		if e.Key == f.Key && inPeriod(e.Time, week) && isKind(e.Kind, store.IncidentKinds) {
			inc++
		}
	}
	if inc > 0 {
		fmt.Fprintf(&b, " It had %s %s.", plural(inc, "incident"), week.text())
	}
	a.Text = b.String()
	for _, d := range notes {
		a.Lines = append(a.Lines, Line{Key: f.Key, Text: "Doctor's note: " + lowerFirst(d.Title), Detail: d.Summary, Severity: d.Severity})
	}
	var mine []tank.Entry
	for _, e := range q.w.Journal {
		if e.Key == f.Key {
			mine = append(mine, e)
		}
	}
	lines, _ := q.entryLines(latestFirst(mine)[:min(5, len(mine))])
	a.Lines = append(a.Lines, lines...)
	return a
}

func (q *query) last(f tank.Fish) Answer {
	a := Answer{Intent: IntentLast, Fish: []string{f.Key}}
	var kinds []string
	var verb string
	switch {
	case q.hasStem("updat", "upgrad", "molt"):
		kinds, verb = []string{tank.KindMolted, tank.KindReborn}, "got a new image"
	case q.hasStem("die", "died", "crash", "fell", "fall"):
		kinds, verb = []string{tank.KindDied, tank.KindOverate}, "went belly-up"
	case q.hasStem("stop"):
		kinds, verb = []string{tank.KindNapping, tank.KindDied, tank.KindOverate}, "stopped"
	case q.hasStem("hatch", "arriv"):
		kinds, verb = []string{tank.KindHatched, tank.KindReturned}, "arrived"
	case q.hasStem("start", "woke", "wake"):
		kinds, verb = []string{tank.KindWoke, tank.KindHatched, tank.KindRestarted}, "started"
	default:
		kinds, verb = []string{tank.KindRestarted, tank.KindWoke, tank.KindFrantic, tank.KindDied, tank.KindOverate}, "restarted"
	}
	var hit []tank.Entry
	for _, e := range q.w.Journal {
		if e.Key == f.Key && isKind(e.Kind, kinds) {
			hit = append(hit, e)
		}
	}
	hit = latestFirst(hit)
	if len(hit) == 0 {
		a.Text = fmt.Sprintf("%s hasn't %s in the last month, as far as the journal knows.", f.Nickname, strings.Replace(verb, "went", "gone", 1))
		if verb == "restarted" && f.State == "running" && !f.StartedAt.IsZero() {
			a.Text += fmt.Sprintf(" It has been up %s.", span(q.w.Now.Sub(f.StartedAt)))
		}
		return a
	}
	e := hit[0]
	a.Text = fmt.Sprintf("%s last %s %s, at %s.", f.Nickname, verb, q.when(e.Time), q.clock(e.Time))
	if e.Detail != "" {
		a.Text += " " + strings.TrimSuffix(e.Detail, ".") + "."
	}
	a.Lines, _ = q.entryLines(hit[:min(5, len(hit))])
	return a
}

// ---------- helpers ----------

func (p period) text() string {
	if p.label == "" {
		return "recently"
	}
	return p.label
}

func (q *query) between(p period, kinds []string) []tank.Entry {
	var out []tank.Entry
	for _, e := range q.w.Journal {
		if inPeriod(e.Time, p) && (kinds == nil || isKind(e.Kind, kinds)) {
			out = append(out, e)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Time.Before(out[j].Time) })
	return out
}

func inPeriod(t time.Time, p period) bool {
	return !t.Before(p.from) && t.Before(p.to.Add(time.Second))
}

func (q *query) inDays(day string) bool {
	from, to := q.per.from.In(q.w.Loc).Format(store.DayFormat), q.per.to.In(q.w.Loc).Format(store.DayFormat)
	if q.per.from.IsZero() {
		from = ""
	}
	if !q.per.to.After(q.per.from) {
		return false
	}
	// A period ending at midnight (yesterday) doesn't include the next day.
	if t := q.per.to.In(q.w.Loc); t.Hour() == 0 && t.Minute() == 0 && t.After(q.per.from) {
		to = t.Add(-time.Minute).Format(store.DayFormat)
	}
	return day >= from && day <= to
}

func isKind(k string, kinds []string) bool {
	for _, x := range kinds {
		if k == x {
			return true
		}
	}
	return false
}

func (q *query) running() []tank.Fish {
	var out []tank.Fish
	for _, f := range q.w.Fish {
		if f.State == "running" {
			out = append(out, f)
		}
	}
	return out
}

// nick is a creature's current name, falling back to the journal's.
func (q *query) nick(key, fallback string) string {
	for _, f := range q.w.Fish {
		if f.Key == key {
			return f.Nickname
		}
	}
	return fallback
}

func (q *query) entryLines(es []tank.Entry) ([]Line, []string) {
	var lines []Line
	var keys []string
	seen := map[string]bool{}
	for _, e := range es {
		lines = append(lines, Line{Key: e.Key, Text: e.Title, Detail: e.Detail, Time: e.Time, Severity: e.Severity})
		if e.Key != "" && !seen[e.Key] {
			keys = append(keys, e.Key)
			seen[e.Key] = true
		}
	}
	return lines, keys
}

// newsworthy keeps the n most important entries, in time order.
func newsworthy(es []tank.Entry, n int) []tank.Entry {
	if len(es) <= n {
		return es
	}
	idx := make([]int, len(es))
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(a, b int) bool {
		ra, rb := keeper.Rank(es[idx[a]].Severity), keeper.Rank(es[idx[b]].Severity)
		if ra != rb {
			return ra > rb
		}
		return es[idx[a]].Time.After(es[idx[b]].Time)
	})
	idx = idx[:n]
	sort.Ints(idx)
	out := make([]tank.Entry, n)
	for i, j := range idx {
		out[i] = es[j]
	}
	return out
}

func latestFirst(es []tank.Entry) []tank.Entry {
	out := append([]tank.Entry(nil), es...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].Time.After(out[j].Time) })
	return out
}

func sortedKeys[V any](m map[string]V, less func(a, b string) bool) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return less(keys[i], keys[j]) })
	return keys
}

func (q *query) clock(t time.Time) string { return t.In(q.w.Loc).Format("15:04") }

// when says which day t was, relative to now.
func (q *query) when(t time.Time) string {
	now := q.w.Now
	t = t.In(q.w.Loc)
	day := func(x time.Time) time.Time { return time.Date(x.Year(), x.Month(), x.Day(), 0, 0, 0, 0, q.w.Loc) }
	switch d := int(day(now).Sub(day(t)).Hours()/24 + 0.5); {
	case d == 0:
		return "today"
	case d == 1:
		return "yesterday"
	case d < 7:
		return "on " + t.Weekday().String()
	default:
		return "on " + t.Format("January 2")
	}
}

func sevFor(n int) string {
	switch {
	case n >= 5:
		return tank.SevBad
	case n >= 2:
		return tank.SevWarn
	}
	return tank.SevInfo
}

func span(d time.Duration) string {
	switch {
	case d < 2*time.Minute:
		return "a minute"
	case d < time.Hour:
		return fmt.Sprintf("%d minutes", int(d.Minutes()))
	case d < 2*time.Hour:
		return "an hour"
	case d < 48*time.Hour:
		return fmt.Sprintf("%d hours", int(d.Hours()))
	case d < 60*24*time.Hour:
		return fmt.Sprintf("%d days", int(d.Hours()/24))
	case d < 365*24*time.Hour:
		return fmt.Sprintf("%d months", int(d.Hours()/24/30.4))
	case d < 730*24*time.Hour:
		if m := int((d.Hours()/24 - 365) / 30.4); m >= 1 {
			return fmt.Sprintf("a year and %s", plural(m, "month"))
		}
		return "a year"
	}
	return fmt.Sprintf("%d years", int(d.Hours()/24/365.25))
}

func pct(v float64) string {
	if v < 10 {
		return fmt.Sprintf("%.1f%%", v)
	}
	return fmt.Sprintf("%.0f%%", v)
}

func times(n int) string {
	switch n {
	case 1:
		return "once"
	case 2:
		return "twice"
	}
	return fmt.Sprintf("%d times", n)
}

func isAre(n int) string {
	if n == 1 {
		return "one creature is"
	}
	return count(n) + " creatures are"
}

var words = []string{"no", "one", "two", "three", "four", "five", "six", "seven", "eight", "nine", "ten"}

func count(n int) string {
	if n >= 0 && n < len(words) {
		return words[n]
	}
	return fmt.Sprint(n)
}

func plural(n int, one string) string {
	if n == 1 {
		return "one " + one
	}
	return count(n) + " " + one + "s"
}

func capFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func lowerFirst(s string) string {
	if len(s) < 2 || strings.ToUpper(s[:2]) == s[:2] { // keep "OOM", "CPU"
		return s
	}
	return strings.ToLower(s[:1]) + s[1:]
}
