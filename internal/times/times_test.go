package times

import (
	"strings"
	"testing"
	"time"

	"github.com/MattHbrook/Tidepool/internal/bio"
	"github.com/MattHbrook/Tidepool/internal/keeper"
	"github.com/MattHbrook/Tidepool/internal/store"
	"github.com/MattHbrook/Tidepool/internal/tank"
)

var loc = time.FixedZone("X", -6*3600)
var day = time.Date(2026, 12, 24, 0, 0, 0, 0, loc)

func at(h, m int) time.Time {
	return day.Add(time.Duration(h)*time.Hour + time.Duration(m)*time.Minute)
}

func entry(t time.Time, key, kind, sev string) tank.Entry {
	return tank.Entry{Time: t, Key: key, Nickname: strings.ToUpper(key[:1]) + key[1:], Kind: kind, Severity: sev, Title: key + " " + kind}
}

func fish() []tank.Fish {
	return []tank.Fish{
		{Key: "plex", Nickname: "Sir Plex", Name: "plex", Species: tank.SpeciesAngelfish, State: "running", MemBytes: 900 << 20, CPU: 12},
		{Key: "db", Nickname: "Crabby", Name: "db", Species: tank.SpeciesCrab, State: "running"},
		{Key: "old", Nickname: "Old", Name: "old", Species: tank.SpeciesFish, State: "exited"},
	}
}

func TestQuietDay(t *testing.T) {
	ed := Write(Input{Day: at(12, 0), Now: at(23, 0).AddDate(0, 0, 1), TankName: "Reef", Fish: fish()})
	if ed.Headline != "All quiet on the reef" || ed.Masthead != "The Reef Times" || ed.Today || ed.Next != "2026-12-25" {
		t.Errorf("quiet: %+v", ed)
	}
	if !strings.Contains(ed.Lead, "nothing happened") || ed.Dateline != "Thursday, December 24, 2026" {
		t.Errorf("lead %q dateline %q", ed.Lead, ed.Dateline)
	}
	if ed.Featured == nil || ed.Featured.Key == "old" {
		t.Errorf("featured a sleeper: %+v", ed.Featured)
	}
	// Stable for a date.
	if again := Write(Input{Day: at(1, 0), Now: at(23, 0), Fish: fish()}); again.Featured.Key != ed.Featured.Key {
		t.Error("creature of the day changed within the day")
	}
}

func TestBusyDay(t *testing.T) {
	in := Input{
		Day: at(9, 0), Now: at(20, 0), TankName: "Tidepool", Fish: fish(),
		First: day.AddDate(0, 0, -9).Add(15 * time.Hour),
		Journal: []tank.Entry{
			entry(day.Add(-time.Minute), "plex", tank.KindDied, tank.SevBad), // yesterday
			entry(at(3, 10), "plex", tank.KindDied, tank.SevBad),
			entry(at(3, 11), "plex", tank.KindWoke, tank.SevGood),
			entry(at(6, 0), "db", tank.KindMolted, tank.SevGood),
			entry(at(9, 0), "db", "diagnosed", tank.SevWarn),
			entry(at(10, 0), "plex", "birthday", tank.SevGood),
			entry(at(11, 0), "db", tank.KindRestarted, tank.SevWarn),
		},
		Days: map[string][]store.Day{
			"plex": {{Day: "2026-12-24", CPUAvg: 20, CPUPeak: 90, MemPeak: 2 << 30, UpMin: 1000, Incidents: 1}},
			"db":   {{Day: "2026-12-24", CPUAvg: 2, CPUPeak: 300, MemPeak: 1 << 30, UpMin: 1440}, {Day: "2026-12-23", CPUAvg: 99, UpMin: 10}},
		},
		Clinic: []keeper.Diagnosis{{Key: "db", Nickname: "Crabby", Code: "tight", Severity: "warn", Title: "Nearly out of room"}},
		Moods:  []store.MoodPoint{{Score: 90}, {Score: 70}, {Score: 80}},
		Bio:    func(string) []bio.Trait { return []bio.Trait{{Name: "Night owl"}} },
	}
	ed := Write(in)
	if !ed.Today || ed.Issue != 10 || ed.Next != "" || ed.Prev != "2026-12-23" {
		t.Errorf("today: issue %d next %q prev %q", ed.Issue, ed.Next, ed.Prev)
	}
	if ed.Headline != "Sir Plex goes belly-up" {
		t.Errorf("headline %q", ed.Headline)
	}
	if ed.Events != 6 || ed.Trouble != 1 || !strings.HasPrefix(ed.Dek, "So far today: six events") {
		t.Errorf("counts %d/%d dek %q", ed.Events, ed.Trouble, ed.Dek)
	}
	if len(ed.Overnight) != 3 || len(ed.Daytime) != 1 || len(ed.Changes) != 1 || len(ed.Birthdays) != 1 {
		t.Errorf("sections: %d overnight %d daytime %d changes %d birthdays", len(ed.Overnight), len(ed.Daytime), len(ed.Changes), len(ed.Birthdays))
	}
	// Today's clinic is the live one, not the journal's notes.
	if len(ed.Clinic) != 1 || ed.Clinic[0].Title != "Nearly out of room" {
		t.Errorf("clinic: %+v", ed.Clinic)
	}
	var awards []string
	for _, r := range ed.Records {
		awards = append(awards, r.Award+":"+r.Key)
	}
	if strings.Join(awards, ",") != "Busiest:plex,Biggest burst:db,Hungriest:plex,Most eventful:plex" {
		t.Errorf("records: %v", awards)
	}
	if ed.Clarity.Min != 70 || ed.Clarity.Max != 90 || ed.Clarity.Avg != 80 {
		t.Errorf("clarity: %+v", ed.Clarity)
	}
	if !strings.Contains(ed.Lead, "Sir Plex went belly-up at 03:10") || !strings.Contains(ed.Lead, "Crabby changed into new scales") {
		t.Errorf("lead: %q", ed.Lead)
	}
	if ed.Featured == nil || len(ed.Featured.Traits) != 1 || !strings.Contains(ed.Featured.Blurb, "night owl") {
		t.Errorf("featured: %+v", ed.Featured)
	}

	// The same day read tomorrow: the clinic column is the day's notes.
	in.Now = at(30, 0)
	in.Clinic = nil
	ed = Write(in)
	if ed.Today || len(ed.Clinic) != 1 || ed.Clinic[0].Kind != "diagnosed" || ed.Next != "2026-12-25" {
		t.Errorf("back issue: today %v clinic %+v", ed.Today, ed.Clinic)
	}
}

func TestHeadlines(t *testing.T) {
	cases := []struct {
		es   []tank.Entry
		want string
	}{
		{[]tank.Entry{entry(at(9, 0), "a", tank.KindDied, tank.SevBad), entry(at(9, 1), "b", tank.KindOverate, tank.SevBad)}, "Two creatures go belly-up"},
		{[]tank.Entry{entry(at(9, 0), "a", "diagnosed", tank.SevBad)}, "Dr. Tidepool is worried about A"},
		{[]tank.Entry{entry(at(9, 0), "a", tank.KindMolted, tank.SevGood), entry(at(9, 0), "b", tank.KindMolted, tank.SevGood), entry(at(9, 0), "c", tank.KindMolted, tank.SevGood)}, "Molting season: three creatures update"},
		{[]tank.Entry{entry(at(9, 0), "a", tank.KindMolted, tank.SevGood), entry(at(9, 0), "b", tank.KindMolted, tank.SevGood)}, "A and B get new scales"},
		{[]tank.Entry{entry(at(9, 0), "a", tank.KindHatched, tank.SevGood)}, "Welcome to the reef, A"},
		{[]tank.Entry{entry(at(9, 0), "a", tank.KindFrantic, tank.SevBad)}, "A few ripples on the reef"},
	}
	for _, c := range cases {
		if got := Write(Input{Day: day, Now: at(30, 0), Journal: c.es}).Headline; got != c.want {
			t.Errorf("%q, want %q", got, c.want)
		}
	}
}

func TestTrimKeepsTrouble(t *testing.T) {
	var es []tank.Entry
	for i := 0; i < 30; i++ {
		es = append(es, entry(at(9, i), "a", tank.KindWoke, tank.SevGood))
	}
	es = append(es, entry(at(10, 0), "a", tank.KindDied, tank.SevBad))
	ed := Write(Input{Day: day, Now: at(30, 0), Journal: es})
	if len(ed.Daytime) != MaxItems || ed.Daytime[len(ed.Daytime)-1].Kind != tank.KindDied {
		t.Errorf("trimmed: %d, last %+v", len(ed.Daytime), ed.Daytime[len(ed.Daytime)-1])
	}
}

func TestClock(t *testing.T) {
	hh, mm, err := ParseClock(" 7:30 ")
	if err != nil || hh != 7 || mm != 30 {
		t.Fatal(hh, mm, err)
	}
	if _, _, err := ParseClock("8am"); err == nil {
		t.Error("8am accepted")
	}
	if got := NextAt(at(6, 0), 8, 0); !got.Equal(at(8, 0)) {
		t.Errorf("next: %v", got)
	}
	if got := NextAt(at(8, 0), 8, 0); !got.Equal(at(32, 0)) {
		t.Errorf("next after: %v", got)
	}
}

func TestLeadNamesEveryDeath(t *testing.T) {
	es := []tank.Entry{entry(at(9, 0), "a", tank.KindDied, tank.SevBad), entry(at(9, 5), "a", tank.KindDied, tank.SevBad), entry(at(10, 0), "b", tank.KindOverate, tank.SevBad)}
	ed := Write(Input{Day: day, Now: at(30, 0), Journal: es})
	if !strings.Contains(ed.Lead, "A went belly-up at 09:00 and B at 10:00.") {
		t.Errorf("lead: %q", ed.Lead)
	}
}
