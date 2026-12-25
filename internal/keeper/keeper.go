// Package keeper is Dr. Tidepool: it reads the evidence the tank already has
// about a creature (memory against its limit, trends, exit codes, healthcheck
// output, restart timing, recent image updates) and writes a diagnosis in
// plain words, with advice and, where it helps, a fix to copy.
//
// The doctor never acts. It only suggests; the person decides.
package keeper

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/MattHbrook/Tidepool/internal/store"
	"github.com/MattHbrook/Tidepool/internal/tank"
)

// Diagnosis codes.
const (
	CodeOOM       = "oom"       // killed for using too much memory
	CodeTight     = "tight"     // close to its memory limit
	CodeLeak      = "leak"      // memory climbing steadily
	CodeCrashLoop = "crashloop" // keeps dying or restarting
	CodeMolt      = "molt"      // started failing right after an image update
	CodeUnhealthy = "unhealthy" // healthcheck failing
	CodeNoRestart = "norestart" // crashed and won't come back on its own
	CodeRitual    = "ritual"    // restarts at the same time most days
	CodeOvertime  = "overtime"  // CPU pegged for a long time
	CodeLongNap   = "nap"       // stopped for weeks
)

// Severities, in the journal's vocabulary.
const (
	SevBad  = tank.SevBad
	SevWarn = tank.SevWarn
	SevInfo = tank.SevInfo
)

// Diagnosis is one finding about one creature.
type Diagnosis struct {
	Key      string    `json:"key"`
	Nickname string    `json:"nickname"`
	Code     string    `json:"code"`
	Severity string    `json:"severity"`
	Title    string    `json:"title"`   // short: "Ran out of memory"
	Summary  string    `json:"summary"` // what's going on, in a sentence or three
	Evidence []string  `json:"evidence"`
	Advice   string    `json:"advice"`
	Fix      string    `json:"fix,omitempty"`     // a snippet to copy
	FixNote  string    `json:"fixNote,omitempty"` // what the snippet is
	Since    time.Time `json:"since"`
}

// Patient is everything the doctor gets to look at for one creature.
type Patient struct {
	Fish    tank.Fish
	Recent  []store.Sample  // per-minute samples, last ~90 minutes, oldest first
	Day     []store.Sample  // 10-minute buckets over the last day (CPU = average, Mem = peak), oldest first
	Journal []tank.Entry    // this creature's journal, last two weeks, newest first
	Open    map[string]bool // codes already open for it, for hysteresis
}

// World is the context around the patient.
type World struct {
	Now     time.Time
	HostMem uint64      // the Docker host's total memory
	Fish    []tank.Fish // everyone in the tank, for "who else is hungry"
	Loc     *time.Location
	// Quote lets diagnoses quote healthcheck output, which can carry the
	// same internal details as logs. On only with TIDEPOOL_LOGS=true.
	Quote bool
}

// Rank orders severities, worst first.
func Rank(sev string) int {
	switch sev {
	case SevBad:
		return 3
	case SevWarn:
		return 2
	case SevInfo:
		return 1
	}
	return 0
}

// Examine runs every rule on one patient. Results are sorted worst first.
func Examine(p Patient, w World) []Diagnosis {
	if w.Loc == nil {
		w.Loc = time.Local
	}
	var out []Diagnosis
	add := func(d *Diagnosis) {
		if d == nil {
			return
		}
		d.Key, d.Nickname = p.Fish.Key, p.Fish.Nickname
		if d.Since.IsZero() {
			d.Since = w.Now
		}
		out = append(out, *d)
	}
	add(oom(p, w))
	leak := leak(p, w)
	add(leak)
	if leak == nil {
		add(tight(p, w))
	}
	molt := brokeAfterMolt(p, w)
	add(molt)
	if molt == nil {
		add(crashLoop(p, w))
	}
	add(unhealthy(p, w))
	add(noRestart(p, w))
	add(ritual(p, w))
	add(overtime(p, w))
	add(longNap(p, w))
	sort.SliceStable(out, func(i, j int) bool { return Rank(out[i].Severity) > Rank(out[j].Severity) })
	return out
}

// ---------- rules ----------

func oom(p Patient, w World) *Diagnosis {
	f := p.Fish
	var last time.Time
	n := 0
	for _, e := range p.Journal {
		if e.Kind == tank.KindOverate && w.Now.Sub(e.Time) <= 72*time.Hour {
			n++
			if e.Time.After(last) {
				last = e.Time
			}
		}
	}
	if n == 0 && !(f.OOMKilled && f.Condition == tank.CondGhost) {
		return nil
	}
	if last.IsZero() {
		last = f.FinishedAt
	}
	d := &Diagnosis{Code: CodeOOM, Severity: SevWarn, Title: "Ran out of memory", Since: last}
	if !last.IsZero() && w.Now.Sub(last) < 24*time.Hour || f.Condition == tank.CondGhost {
		d.Severity = SevBad
	}
	peak := peakMem(p)
	when := "recently"
	if !last.IsZero() {
		when = ago(w.Now, last)
	}
	times := "once"
	if n > 1 {
		times = fmt.Sprintf("%d times in three days", n)
	}
	d.Evidence = append(d.Evidence, fmt.Sprintf("Killed by the kernel for using too much memory, %s (%s)", when, times))
	if f.MemCap > 0 {
		next := niceLimit(uint64(float64(max(peak, f.MemCap)) * 1.5))
		d.Summary = fmt.Sprintf("%s hit its %s memory limit and the kernel killed it. It needs more room than it's allowed.",
			f.Nickname, Bytes(f.MemCap))
		if peak > 0 {
			d.Evidence = append(d.Evidence, fmt.Sprintf("Peaked at %s against a limit of %s", Bytes(peak), Bytes(f.MemCap)))
		}
		d.Advice = fmt.Sprintf("Raise its memory limit to about %s. If it keeps growing even then, it may be leaking: check for an update.", Bytes(next))
		d.Fix, d.FixNote = limitFix(f, next)
		return d
	}
	d.Summary = fmt.Sprintf("%s has no memory limit, so it was killed because the whole host ran low on memory.", f.Nickname)
	if w.HostMem > 0 {
		var used uint64
		for _, o := range w.Fish {
			used += o.MemBytes
		}
		d.Evidence = append(d.Evidence, fmt.Sprintf("Creatures are using %s of the host's %s right now", Bytes(used), Bytes(w.HostMem)))
	}
	if hungry := hungriest(w.Fish, f.Key, 3); len(hungry) > 0 {
		d.Evidence = append(d.Evidence, "Hungriest neighbours: "+strings.Join(hungry, ", "))
	}
	d.Advice = "Give the hungriest creatures memory limits, so one of them can't starve the rest. A limit makes the greedy one restart instead of whoever happens to be unlucky."
	if peak > 0 {
		d.Fix, d.FixNote = limitFix(f, niceLimit(uint64(float64(peak)*1.5)))
	}
	return d
}

func tight(p Patient, w World) *Diagnosis {
	f := p.Fish
	// Open at 90%, close below 85%, so a creature hovering at the line
	// doesn't get diagnosed and cured every few minutes.
	line := f.MemCap * 9 / 10
	if p.Open[CodeTight] {
		line = f.MemCap * 85 / 100
	}
	if f.State != "running" || f.MemCap == 0 || f.MemBytes < line {
		return nil
	}
	pct := float64(f.MemBytes) / float64(f.MemCap) * 100
	next := niceLimit(uint64(float64(f.MemCap) * 1.5))
	d := &Diagnosis{
		Code: CodeTight, Severity: SevWarn, Title: "Nearly out of room",
		Summary:  fmt.Sprintf("%s is using %.0f%% of its memory limit. If it needs a little more, the kernel will kill it.", f.Nickname, pct),
		Evidence: []string{fmt.Sprintf("Using %s of a %s limit", Bytes(f.MemBytes), Bytes(f.MemCap))},
		Advice:   fmt.Sprintf("Raise the limit to about %s, or keep an eye on it if this is its normal working size.", Bytes(next)),
	}
	if s, _, ok := slope(p.Recent, f.StartedAt, 20); ok && s > 0 {
		d.Evidence = append(d.Evidence, fmt.Sprintf("Growing about %s per hour over the last hour", Bytes(uint64(s))))
	}
	d.Fix, d.FixNote = limitFix(f, next)
	return d
}

func leak(p Patient, w World) *Diagnosis {
	f := p.Fish
	if f.State != "running" {
		return nil
	}
	perHour, r2, ok := slope(p.Day, f.StartedAt.Add(10*time.Minute), 36) // 6+ hours of buckets
	if !ok || perHour <= 0 || r2 < 0.8 {
		return nil
	}
	var pts []store.Sample
	for _, s := range p.Day {
		if s.Time.After(f.StartedAt.Add(10 * time.Minute)) {
			pts = append(pts, s)
		}
	}
	first := float64(pts[0].Mem)
	span := pts[len(pts)-1].Time.Sub(pts[0].Time).Hours()
	grown := perHour * span
	if grown < 50<<20 || grown < first*0.15 {
		return nil
	}
	d := &Diagnosis{
		Code: CodeLeak, Severity: SevWarn, Title: "Slow memory leak",
		Summary: fmt.Sprintf("%s's memory has climbed steadily since it started and hasn't levelled off. That's usually a leak, or a cache with no ceiling.", f.Nickname),
		Evidence: []string{
			fmt.Sprintf("Grew from %s to %s over %s", Bytes(uint64(first)), Bytes(f.MemBytes), hours(span)),
			fmt.Sprintf("About %s per hour, in a steady line", Bytes(uint64(perHour))),
		},
		Advice: "Check for an update first: leaks often get fixed. Until then, a nightly restart is the usual band-aid, and a memory limit stops it from crowding out the rest of the tank.",
		Since:  pts[0].Time,
	}
	if f.MemCap > 0 && f.MemBytes < f.MemCap {
		left := float64(f.MemCap-f.MemBytes) / perHour
		d.Evidence = append(d.Evidence, fmt.Sprintf("At this rate it reaches its %s limit in about %s", Bytes(f.MemCap), hours(left)))
		if left < 12 {
			d.Severity = SevBad
			d.Title = "Leaking toward its limit"
		}
		d.Fix, d.FixNote = limitFix(f, niceLimit(uint64(float64(f.MemCap)*1.5)))
	} else if f.MemCap == 0 && w.HostMem > 0 {
		d.Evidence = append(d.Evidence, fmt.Sprintf("It has no limit, so it can keep growing into the host's %s", Bytes(w.HostMem)))
		d.Fix, d.FixNote = limitFix(f, niceLimit(uint64(float64(f.MemBytes)*1.5)))
	}
	return d
}

var troubleKinds = map[string]bool{
	tank.KindDied: true, tank.KindOverate: true, tank.KindRestarted: true, tank.KindFrantic: true,
}

func crashLoop(p Patient, w World) *Diagnosis {
	f := p.Fish
	n := 0
	var first time.Time
	for _, e := range p.Journal {
		if troubleKinds[e.Kind] && w.Now.Sub(e.Time) <= time.Hour {
			n++
			first = e.Time
		}
	}
	if n < 3 && f.Condition != tank.CondFrantic {
		return nil
	}
	code, known := exitCode(f, p.Journal)
	d := &Diagnosis{Code: CodeCrashLoop, Severity: SevBad, Title: "Stuck in a crash loop", Since: first}
	if n >= 3 {
		d.Evidence = append(d.Evidence, fmt.Sprintf("Died or restarted %d times in the last hour", n))
	} else {
		d.Evidence = append(d.Evidence, "Docker keeps restarting it")
	}
	if f.DockerRestart > 0 {
		d.Evidence = append(d.Evidence, fmt.Sprintf("Docker has restarted this container %d times", f.DockerRestart))
	}
	d.Summary = fmt.Sprintf("%s starts, falls over and starts again.", f.Nickname)
	if known {
		d.Evidence = append(d.Evidence, fmt.Sprintf("Last exit code %d: %s", code, tank.ExitMeaning(code)))
		d.Summary += " " + exitAdvice(code, f.OOMKilled)
	} else {
		d.Summary += " " + exitAdvice(1, false)
	}
	d.Advice = "Its logs will say why: look at the last lines before it exits (the Logs section on its card, if TIDEPOOL_LOGS is on, or `docker logs`)."
	d.Fix, d.FixNote = "docker logs --tail 50 "+bareName(f), "see the last lines it wrote"
	return d
}

func brokeAfterMolt(p Patient, w World) *Diagnosis {
	f := p.Fish
	var molt *tank.Entry
	for i := range p.Journal {
		e := &p.Journal[i]
		if e.Kind == tank.KindMolted && w.Now.Sub(e.Time) <= 24*time.Hour {
			molt = e
			break // newest first
		}
	}
	if molt == nil {
		return nil
	}
	var trouble []tank.Entry
	for _, e := range p.Journal {
		if e.Time.Before(molt.Time) || e.Time.Sub(molt.Time) > 3*time.Hour {
			continue
		}
		if troubleKinds[e.Kind] || e.Kind == tank.KindSick {
			trouble = append(trouble, e)
		}
	}
	failing := f.Condition == tank.CondGhost || f.Condition == tank.CondSick || f.Condition == tank.CondFrantic
	if len(trouble) == 0 || (!failing && len(trouble) < 2) {
		return nil
	}
	firstTrouble := trouble[len(trouble)-1] // oldest
	d := &Diagnosis{
		Code: CodeMolt, Severity: SevBad, Title: "Broke after an update",
		Since:   molt.Time,
		Summary: fmt.Sprintf("%s started having trouble %s after its image was updated. The new version is the prime suspect.", f.Nickname, gap(firstTrouble.Time.Sub(molt.Time))),
		Evidence: []string{
			fmt.Sprintf("Molted at %s: %s", molt.Time.In(w.Loc).Format("15:04"), strings.TrimPrefix(molt.Detail, "Image updated: ")),
			fmt.Sprintf("First trouble at %s: %s", firstTrouble.Time.In(w.Loc).Format("15:04"), strings.ToLower(firstTrouble.Detail)),
		},
		Advice: "Read the release notes for this version, or roll back to the previous one until a fix lands.",
	}
	if len(trouble) > 1 {
		d.Evidence = append(d.Evidence, fmt.Sprintf("%d incidents since the update", len(trouble)))
	}
	repo := imageRepo(f.Image)
	if old := tank.MoltedFrom(molt.Detail); old != "" {
		d.Fix = fmt.Sprintf("docker tag %s %s:rollback\n# then, in its Compose file:  image: %s:rollback", old, repo, repo)
		d.FixNote = "if the old image is still on the host (docker image ls), pin it under a new tag"
	} else {
		d.Fix = fmt.Sprintf("image: %s:<previous version>", repo)
		d.FixNote = "pin the version that worked in its Compose file"
	}
	return d
}

func unhealthy(p Patient, w World) *Diagnosis {
	f := p.Fish
	if f.Condition != tank.CondSick {
		return nil
	}
	var since time.Time
	for _, e := range p.Journal {
		if e.Kind == tank.KindSick {
			since = e.Time
			break
		}
	}
	d := &Diagnosis{
		Code: CodeUnhealthy, Severity: SevBad, Title: "Failing its healthcheck",
		Summary: fmt.Sprintf("%s is running, but its own healthcheck says it isn't working.", f.Nickname),
		Since:   since,
	}
	if !since.IsZero() {
		d.Evidence = append(d.Evidence, "Unhealthy since "+ago(w.Now, since))
	}
	out := strings.TrimSpace(f.HealthOutput)
	if out != "" && w.Quote {
		d.Evidence = append(d.Evidence, "Healthcheck said: "+clip(oneLine(out), 220))
	}
	d.Advice = healthAdvice(out)
	return d
}

func noRestart(p Patient, w World) *Diagnosis {
	f := p.Fish
	if f.Condition != tank.CondGhost || (f.RestartPolicy != "" && f.RestartPolicy != "no") {
		return nil
	}
	svc := f.Service
	if svc == "" {
		svc = bareName(f)
	}
	return &Diagnosis{
		Code: CodeNoRestart, Severity: SevWarn, Title: "Won't come back on its own",
		Summary:  fmt.Sprintf("%s crashed, and it has no restart policy, so Docker will leave it down until someone starts it.", f.Nickname),
		Evidence: []string{"Restart policy: " + orNone(f.RestartPolicy)},
		Advice:   "If it should always be running, give it a restart policy. Then a crash, or a reboot of the host, fixes itself.",
		Fix:      fmt.Sprintf("services:\n  %s:\n    restart: unless-stopped", svc),
		FixNote:  "in its Compose file, or: docker update --restart unless-stopped " + bareName(f),
		Since:    f.FinishedAt,
	}
}

func ritual(p Patient, w World) *Diagnosis {
	type hit struct {
		day string
		min int
	}
	byHour := map[int][]hit{}
	for _, e := range p.Journal {
		switch e.Kind {
		case tank.KindRestarted, tank.KindDied, tank.KindOverate, tank.KindReborn:
		default:
			continue
		}
		if w.Now.Sub(e.Time) > 14*24*time.Hour {
			continue
		}
		t := e.Time.In(w.Loc)
		byHour[t.Hour()] = append(byHour[t.Hour()], hit{t.Format("Mon 2 Jan"), t.Hour()*60 + t.Minute()})
	}
	best, bestDays := -1, 0
	var bestHits []hit
	for h := 0; h < 24; h++ {
		// An hour and its neighbour, so 02:58 and 03:04 count together.
		hits := append(append([]hit(nil), byHour[h]...), byHour[(h+1)%24]...)
		days := map[string]bool{}
		for _, x := range hits {
			days[x.day] = true
		}
		if len(days) > bestDays {
			best, bestDays, bestHits = h, len(days), hits
		}
	}
	if best < 0 || bestDays < 3 {
		return nil
	}
	sum := 0
	for _, x := range bestHits {
		m := x.min
		if best == 23 && m < 60 {
			m += 24 * 60 // midnight wrap
		}
		sum += m
	}
	avg := (sum / len(bestHits)) % (24 * 60)
	at := fmt.Sprintf("%02d:%02d", avg/60, avg%60)
	return &Diagnosis{
		Code: CodeRitual, Severity: SevInfo, Title: "A nightly ritual",
		Summary:  fmt.Sprintf("%s restarts around %s on most days. Something on a schedule is doing that.", p.Fish.Nickname, at),
		Evidence: []string{fmt.Sprintf("Restarted around %s on %d of the last 14 days", at, bestDays)},
		Advice:   "Usually that's an updater (Watchtower, Diun, a NAS's app updates), a backup that stops containers, or a cron job. If you know what it is, all's well; if you don't, that's worth finding out.",
	}
}

func overtime(p Patient, w World) *Diagnosis {
	f := p.Fish
	if f.State != "running" || len(p.Recent) < 25 {
		return nil
	}
	cut := w.Now.Add(-30 * time.Minute)
	n, sum := 0, 0.0
	for _, s := range p.Recent {
		if s.Time.Before(cut) {
			continue
		}
		if s.CPU < tank.BusyCPU {
			return nil
		}
		n++
		sum += s.CPU
	}
	if n < 25 {
		return nil
	}
	// How long has it been at it? Walk back through the day's buckets.
	since := cut
	for i := len(p.Day) - 1; i >= 0 && p.Day[i].CPU >= tank.BusyCPU; i-- {
		since = p.Day[i].Time.Add(-10 * time.Minute)
	}
	d := &Diagnosis{
		Code: CodeOvertime, Severity: SevInfo, Title: "Working overtime",
		Summary:  fmt.Sprintf("%s has been flat out for %s.", f.Nickname, gap(w.Now.Sub(since))),
		Evidence: []string{fmt.Sprintf("Averaging %.0f%% CPU (100%% is one core)", sum/float64(n))},
		Advice:   "If it's transcoding, indexing or importing, that's just work. If nothing like that should be happening, it may be stuck in a loop: a restart will tell.",
		Since:    since,
	}
	if w.Now.Sub(since) >= 2*time.Hour {
		d.Severity = SevWarn
	}
	return d
}

func longNap(p Patient, w World) *Diagnosis {
	f := p.Fish
	if f.Condition != tank.CondSleeping || f.FinishedAt.IsZero() || w.Now.Sub(f.FinishedAt) < 30*24*time.Hour {
		return nil
	}
	return &Diagnosis{
		Code: CodeLongNap, Severity: SevInfo, Title: "A very long nap",
		Summary:  fmt.Sprintf("%s has been stopped for %s.", f.Nickname, gap(w.Now.Sub(f.FinishedAt))),
		Evidence: []string{"Stopped " + f.FinishedAt.In(w.Loc).Format("2 January 2006")},
		Advice:   "If you don't need it any more, removing it tidies the tank (its volumes stay unless you remove them too). If it's a job that runs now and then, all's well.",
		Fix:      "docker rm " + bareName(f),
		FixNote:  "or take it out of its Compose file",
		Since:    f.FinishedAt,
	}
}

// ---------- helpers ----------

func peakMem(p Patient) uint64 {
	var peak uint64
	for _, s := range p.Day {
		peak = max(peak, s.Mem)
	}
	for _, s := range p.Recent {
		peak = max(peak, s.Mem)
	}
	return max(peak, p.Fish.MemBytes)
}

// slope fits a line to memory over time (points after `after`) and returns
// the growth in bytes per hour and how well the line fits (R²).
func slope(pts []store.Sample, after time.Time, minPts int) (perHour, r2 float64, ok bool) {
	var xs, ys []float64
	for _, s := range pts {
		if !after.IsZero() && s.Time.Before(after) {
			continue
		}
		xs = append(xs, float64(s.Time.Unix())/3600)
		ys = append(ys, float64(s.Mem))
	}
	n := float64(len(xs))
	if len(xs) < minPts {
		return 0, 0, false
	}
	var sx, sy, sxx, sxy, syy float64
	for i := range xs {
		sx += xs[i]
		sy += ys[i]
		sxx += xs[i] * xs[i]
		sxy += xs[i] * ys[i]
		syy += ys[i] * ys[i]
	}
	den := n*sxx - sx*sx
	if den == 0 {
		return 0, 0, false
	}
	b := (n*sxy - sx*sy) / den
	vy := n*syy - sy*sy
	if vy <= 0 {
		return b, 0, true
	}
	r := (n*sxy - sx*sy) / math.Sqrt(den*vy)
	return b, r * r, true
}

func exitCode(f tank.Fish, journal []tank.Entry) (int, bool) {
	if f.Condition == tank.CondGhost {
		return f.ExitCode, true
	}
	if code, ok := tank.ExitCodeFromStatus(f.Status); ok {
		return code, true
	}
	if strings.HasPrefix(f.Status, "Restarting (") {
		if code, ok := tank.ExitCodeFromStatus("Exited" + strings.TrimPrefix(f.Status, "Restarting")); ok {
			return code, true
		}
	}
	for _, e := range journal {
		if e.Kind == tank.KindDied {
			var code int
			if _, err := fmt.Sscanf(e.Detail, "Exited with code %d", &code); err == nil {
				return code, true
			}
		}
	}
	return 0, false
}

func exitAdvice(code int, oom bool) string {
	switch {
	case oom:
		return "The kernel is killing it for using too much memory."
	case code == 127:
		return "Exit 127 means the command it tries to run isn't in the image: often a broken image, or a wrong command or entrypoint override."
	case code == 126:
		return "Exit 126 means the command is there but can't run: wrong permissions, or a binary built for a different CPU (arm64 vs amd64)."
	case code == 139:
		return "Exit 139 is a segfault: often an image built for a different CPU architecture, or a bug in a native library."
	case code == 137:
		return "Exit 137 means something killed it with SIGKILL: a stop that timed out, or the kernel."
	case code == 125:
		return "Exit 125 means Docker couldn't start it at all: a port already in use, or a mount that doesn't exist."
	case code == 143 || code == 0:
		return "It exits cleanly each time, so it probably thinks it's finished: a one-shot job running with an always-restart policy?"
	}
	return "The app errors out as it starts. That's usually configuration: a missing environment variable or file, a volume it can't write to, or a database it can't reach."
}

func healthAdvice(out string) string {
	o := strings.ToLower(out)
	switch {
	case o == "":
		return "Check what its healthcheck tests (docker inspect shows it) and its logs from around the time it turned sick."
	case strings.Contains(o, "executable file not found") || strings.Contains(o, "not found") && (strings.Contains(o, "curl") || strings.Contains(o, "wget")):
		return "The healthcheck tool itself isn't in the image (no curl or wget), so the check can never pass. The app may be fine: change the healthcheck to a command the image has, or remove it."
	case strings.Contains(o, "connection refused"):
		return "Nothing is listening where the healthcheck knocks. Either the app hasn't finished starting, it crashed inside the container, or it listens on a different port than the check expects."
	case strings.Contains(o, "timeout") || strings.Contains(o, "timed out") || strings.Contains(o, "deadline exceeded"):
		return "The app is too slow to answer. It may be overloaded (look at its CPU and memory), waiting on a database, or the healthcheck timeout may just be too tight."
	case strings.Contains(o, " 401") || strings.Contains(o, " 403") || strings.Contains(o, "unauthorized") || strings.Contains(o, "forbidden"):
		return "The healthcheck is being turned away: the endpoint it checks now needs a login. Point the check at an unauthenticated health URL."
	case strings.Contains(o, " 500") || strings.Contains(o, " 502") || strings.Contains(o, " 503") || strings.Contains(o, " 504"):
		return "The app answers, but says it's broken. Its logs will say why; often a dependency (database, cache, disk) is unavailable."
	case strings.Contains(o, "could not resolve") || strings.Contains(o, "name resolution") || strings.Contains(o, "no such host"):
		return "The healthcheck can't resolve a hostname: a network or DNS problem inside the container."
	}
	return "Read what the healthcheck said above, and its logs from around the time it turned sick."
}

// limitFix is a Compose snippet (and a docker update alternative) that sets
// a memory limit.
func limitFix(f tank.Fish, limit uint64) (string, string) {
	svc := f.Service
	if svc == "" {
		svc = bareName(f)
	}
	v := composeSize(limit)
	return fmt.Sprintf("services:\n  %s:\n    mem_limit: %s", svc, v),
		fmt.Sprintf("in its Compose file, or right now: docker update --memory %s --memory-swap %s %s", v, v, bareName(f))
}

// niceLimit rounds a size up to a tidy number: 256 MB steps below 2 GB,
// then whole gigabytes.
func niceLimit(b uint64) uint64 {
	const mb, gb = 1 << 20, 1 << 30
	if b < 512*mb {
		step := uint64(64 * mb)
		return (b + step - 1) / step * step
	}
	if b < 2*gb {
		step := uint64(256 * mb)
		return (b + step - 1) / step * step
	}
	return (b + gb - 1) / gb * gb
}

func composeSize(b uint64) string {
	if b%(1<<30) == 0 {
		return fmt.Sprintf("%dg", b>>30)
	}
	return fmt.Sprintf("%dm", b>>20)
}

// Bytes formats a size like the UI does.
func Bytes(b uint64) string {
	units := []string{"B", "KB", "MB", "GB", "TB"}
	v := float64(b)
	i := 0
	for v >= 1024 && i < len(units)-1 {
		v /= 1024
		i++
	}
	if v < 10 && i > 0 {
		return fmt.Sprintf("%.1f %s", v, units[i])
	}
	return fmt.Sprintf("%.0f %s", v, units[i])
}

func hungriest(fish []tank.Fish, except string, n int) []string {
	list := append([]tank.Fish(nil), fish...)
	sort.Slice(list, func(i, j int) bool { return list[i].MemBytes > list[j].MemBytes })
	var out []string
	for _, f := range list {
		if f.Key == except || f.MemBytes == 0 {
			continue
		}
		out = append(out, fmt.Sprintf("%s (%s)", f.Nickname, Bytes(f.MemBytes)))
		if len(out) == n {
			break
		}
	}
	return out
}

func bareName(f tank.Fish) string {
	_, name := tank.SplitHost(f.Name)
	return name
}

func imageRepo(image string) string {
	if i := strings.Index(image, "@"); i >= 0 {
		image = image[:i]
	}
	// A tag is after the last colon that comes after the last slash.
	if i := strings.LastIndex(image, ":"); i > strings.LastIndex(image, "/") {
		image = image[:i]
	}
	return image
}

func ago(now, t time.Time) string {
	d := now.Sub(t)
	switch {
	case d < 2*time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%d minutes ago", int(d.Minutes()))
	case d < 2*time.Hour:
		return "an hour ago"
	case d < 48*time.Hour:
		return fmt.Sprintf("%d hours ago", int(d.Hours()))
	}
	return fmt.Sprintf("%d days ago", int(d.Hours()/24))
}

func gap(d time.Duration) string {
	switch {
	case d < 2*time.Minute:
		return "a minute"
	case d < time.Hour:
		return fmt.Sprintf("%d minutes", int(d.Minutes()))
	case d < 2*time.Hour:
		return "an hour"
	case d < 48*time.Hour:
		return fmt.Sprintf("%d hours", int(d.Hours()))
	}
	return fmt.Sprintf("%d days", int(d.Hours()/24))
}

func hours(h float64) string {
	switch {
	case h < 1:
		return fmt.Sprintf("%d minutes", int(h*60))
	case h < 1.5:
		return "an hour"
	case h < 48:
		return fmt.Sprintf("%.0f hours", h)
	}
	return fmt.Sprintf("%.0f days", h/24)
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}
