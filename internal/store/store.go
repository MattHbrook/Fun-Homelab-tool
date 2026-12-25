// Package store persists Tidepool's memory in a single SQLite file:
// what each creature looked like last time, the journal, nicknames and
// per-minute metric samples for sparklines.
package store

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/MattHbrook/Tidepool/internal/tank"

	_ "modernc.org/sqlite"
)

// Store wraps the SQLite database.
type Store struct {
	db *sql.DB
}

const schema = `
CREATE TABLE IF NOT EXISTS fish (
	key         TEXT PRIMARY KEY,
	id          TEXT NOT NULL DEFAULT '',
	image_id    TEXT NOT NULL DEFAULT '',
	image       TEXT NOT NULL DEFAULT '',
	state       TEXT NOT NULL DEFAULT '',
	health      TEXT NOT NULL DEFAULT '',
	exit_code   INTEGER NOT NULL DEFAULT 0,
	oom_killed  INTEGER NOT NULL DEFAULT 0,
	started_at  INTEGER NOT NULL DEFAULT 0,
	display     TEXT NOT NULL DEFAULT '',
	species     TEXT NOT NULL DEFAULT '',
	gone        INTEGER NOT NULL DEFAULT 0,
	first_seen  INTEGER NOT NULL,
	last_seen   INTEGER NOT NULL,
	restarts    INTEGER NOT NULL DEFAULT 0,
	molts       INTEGER NOT NULL DEFAULT 0,
	nickname    TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS journal (
	id        INTEGER PRIMARY KEY AUTOINCREMENT,
	ts        INTEGER NOT NULL,
	key       TEXT NOT NULL,
	nickname  TEXT NOT NULL,
	species   TEXT NOT NULL DEFAULT '',
	kind      TEXT NOT NULL,
	severity  TEXT NOT NULL,
	title     TEXT NOT NULL,
	detail    TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS journal_ts ON journal(ts);
CREATE INDEX IF NOT EXISTS journal_key ON journal(key, ts);
CREATE TABLE IF NOT EXISTS samples (
	key  TEXT NOT NULL,
	ts   INTEGER NOT NULL,
	cpu  REAL NOT NULL,
	mem  INTEGER NOT NULL,
	PRIMARY KEY (key, ts)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS samples_ts ON samples(ts);
CREATE TABLE IF NOT EXISTS diagnoses (
	key   TEXT NOT NULL,
	code  TEXT NOT NULL,
	since INTEGER NOT NULL,
	body  TEXT NOT NULL,
	PRIMARY KEY (key, code)
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS daily (
	key       TEXT NOT NULL,
	day       TEXT NOT NULL,
	cpu_avg   REAL NOT NULL,
	cpu_peak  REAL NOT NULL,
	cpu_night REAL NOT NULL,
	cpu_day   REAL NOT NULL,
	mem_avg   INTEGER NOT NULL,
	mem_peak  INTEGER NOT NULL,
	up_min    INTEGER NOT NULL,
	incidents INTEGER NOT NULL,
	PRIMARY KEY (key, day)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS daily_day ON daily(day);
CREATE TABLE IF NOT EXISTS moods (
	ts    INTEGER PRIMARY KEY,
	score INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS watched (
	day     TEXT PRIMARY KEY,
	minutes INTEGER NOT NULL
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS meta (
	k TEXT PRIMARY KEY,
	v TEXT NOT NULL
);
`

// Open opens (creating if needed) the database at path.
func Open(path string) (*Store, error) {
	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("create data dir: %w", err)
		}
	}
	dsn := fmt.Sprintf("file:%s?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(ON)", path)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // SQLite: one writer; keeps things simple and safe
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return &Store{db: db}, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// Ping checks the database is usable.
func (s *Store) Ping(ctx context.Context) error { return s.db.PingContext(ctx) }

// FishRecord is a persisted creature.
type FishRecord struct {
	Memory    tank.Memory
	FirstSeen time.Time
	LastSeen  time.Time
	Restarts  int
	Molts     int
	Nickname  string // user-chosen; empty = auto
}

func unix(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}

func fromUnix(ms int64) time.Time {
	if ms == 0 {
		return time.Time{}
	}
	return time.UnixMilli(ms).UTC()
}

// LoadFish returns every creature the tank has ever known, keyed by name.
func (s *Store) LoadFish(ctx context.Context) (map[string]FishRecord, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT key,id,image_id,image,state,health,exit_code,oom_killed,
		started_at,display,species,gone,first_seen,last_seen,restarts,molts,nickname FROM fish`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]FishRecord{}
	for rows.Next() {
		var r FishRecord
		var oom, gone int
		var started, first, last int64
		m := &r.Memory
		if err := rows.Scan(&m.Key, &m.ID, &m.ImageID, &m.Image, &m.State, &m.Health, &m.ExitCode, &oom,
			&started, &m.Nickname, &m.Species, &gone, &first, &last, &r.Restarts, &r.Molts, &r.Nickname); err != nil {
			return nil, err
		}
		m.OOMKilled, m.Gone = oom == 1, gone == 1
		m.StartedAt = fromUnix(started)
		r.FirstSeen, r.LastSeen = fromUnix(first), fromUnix(last)
		out[m.Key] = r
	}
	return out, rows.Err()
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// SaveFish upserts creature records (but never overwrites a user nickname).
func (s *Store) SaveFish(ctx context.Context, recs []FishRecord) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO fish
		(key,id,image_id,image,state,health,exit_code,oom_killed,started_at,display,species,gone,first_seen,last_seen,restarts,molts)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(key) DO UPDATE SET id=excluded.id, image_id=excluded.image_id, image=excluded.image,
		state=excluded.state, health=excluded.health, exit_code=excluded.exit_code, oom_killed=excluded.oom_killed,
		started_at=excluded.started_at, display=excluded.display, species=excluded.species, gone=excluded.gone,
		last_seen=excluded.last_seen, restarts=excluded.restarts, molts=excluded.molts`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, r := range recs {
		m := r.Memory
		if _, err := stmt.ExecContext(ctx, m.Key, m.ID, m.ImageID, m.Image, m.State, m.Health, m.ExitCode,
			b2i(m.OOMKilled), unix(m.StartedAt), m.Nickname, m.Species, b2i(m.Gone),
			unix(r.FirstSeen), unix(r.LastSeen), r.Restarts, r.Molts); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// SetNickname stores a user-chosen nickname ("" resets to the automatic one).
func (s *Store) SetNickname(ctx context.Context, key, nickname string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE fish SET nickname=? WHERE key=?`, nickname, key)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ErrNotFound is returned when a creature doesn't exist.
var ErrNotFound = fmt.Errorf("not found")

// AddEntries appends journal entries and fills in their IDs.
func (s *Store) AddEntries(ctx context.Context, entries []tank.Entry) error {
	if len(entries) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for i := range entries {
		e := &entries[i]
		res, err := tx.ExecContext(ctx, `INSERT INTO journal (ts,key,nickname,species,kind,severity,title,detail)
			VALUES (?,?,?,?,?,?,?,?)`, unix(e.Time), e.Key, e.Nickname, e.Species, e.Kind, e.Severity, e.Title, e.Detail)
		if err != nil {
			return err
		}
		e.ID, _ = res.LastInsertId()
	}
	return tx.Commit()
}

// JournalQuery filters journal reads.
type JournalQuery struct {
	Key      string // only this creature
	BeforeID int64  // pagination: entries with id < BeforeID
	Since    time.Time
	Severity string
	Limit    int
}

// Journal returns entries newest first.
func (s *Store) Journal(ctx context.Context, q JournalQuery) ([]tank.Entry, error) {
	if q.Limit <= 0 || q.Limit > 500 {
		q.Limit = 100
	}
	where, args := "1=1", []any{}
	if q.Key != "" {
		where += " AND key=?"
		args = append(args, q.Key)
	}
	if q.BeforeID > 0 {
		where += " AND id<?"
		args = append(args, q.BeforeID)
	}
	if !q.Since.IsZero() {
		where += " AND ts>=?"
		args = append(args, unix(q.Since))
	}
	if q.Severity != "" {
		where += " AND severity=?"
		args = append(args, q.Severity)
	}
	args = append(args, q.Limit)
	rows, err := s.db.QueryContext(ctx, `SELECT id,ts,key,nickname,species,kind,severity,title,detail FROM journal
		WHERE `+where+` ORDER BY id DESC LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []tank.Entry{}
	for rows.Next() {
		var e tank.Entry
		var ts int64
		if err := rows.Scan(&e.ID, &ts, &e.Key, &e.Nickname, &e.Species, &e.Kind, &e.Severity, &e.Title, &e.Detail); err != nil {
			return nil, err
		}
		e.Time = fromUnix(ts)
		out = append(out, e)
	}
	return out, rows.Err()
}

// notMood lists journal kinds that don't cloud the water: the doctor's notes
// repeat trouble the tank has already counted.
const notMood = `('diagnosed','cured','birthday')`

// CountSince counts journal entries of a severity since t.
func (s *Store) CountSince(ctx context.Context, severity string, t time.Time) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM journal WHERE severity=? AND ts>=? AND kind NOT IN `+notMood, severity, unix(t)).Scan(&n)
	return n, err
}

// CountSinceByKey counts journal entries of a severity since t, per creature key.
func (s *Store) CountSinceByKey(ctx context.Context, severity string, t time.Time) (map[string]int, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT key, COUNT(*) FROM journal WHERE severity=? AND ts>=? AND kind NOT IN `+notMood+` GROUP BY key`, severity, unix(t))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var k string
		var n int
		if err := rows.Scan(&k, &n); err != nil {
			return nil, err
		}
		out[k] = n
	}
	return out, rows.Err()
}

// Sample is one per-minute metric point.
type Sample struct {
	Time time.Time `json:"t"`
	CPU  float64   `json:"cpu"`
	Mem  uint64    `json:"mem"`
}

// AddSamples records one point per creature, bucketed to the minute
// (a later write in the same minute replaces the earlier one).
func (s *Store) AddSamples(ctx context.Context, t time.Time, points map[string]Sample) error {
	if len(points) == 0 {
		return nil
	}
	bucket := t.Truncate(time.Minute)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.PrepareContext(ctx, `INSERT OR REPLACE INTO samples (key,ts,cpu,mem) VALUES (?,?,?,?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for k, p := range points {
		if _, err := stmt.ExecContext(ctx, k, unix(bucket), p.CPU, int64(p.Mem)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Samples returns a creature's points since t, oldest first.
func (s *Store) Samples(ctx context.Context, key string, since time.Time) ([]Sample, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT ts,cpu,mem FROM samples WHERE key=? AND ts>=? ORDER BY ts`, key, unix(since))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Sample{}
	for rows.Next() {
		var ts, mem int64
		var p Sample
		if err := rows.Scan(&ts, &p.CPU, &mem); err != nil {
			return nil, err
		}
		p.Time, p.Mem = fromUnix(ts), uint64(mem)
		out = append(out, p)
	}
	return out, rows.Err()
}

// Prune deletes samples and journal entries older than the retention windows.
func (s *Store) Prune(ctx context.Context, now time.Time, sampleKeep, journalKeep time.Duration) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM samples WHERE ts<?`, unix(now.Add(-sampleKeep))); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM journal WHERE ts<?`, unix(now.Add(-journalKeep))); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM moods WHERE ts<?`, unix(now.Add(-journalKeep))); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM watched WHERE day<?`, now.AddDate(-1, 0, -1).Format(DayFormat)); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM daily WHERE day<?`, now.AddDate(-1, 0, -1).Format(DayFormat)); err != nil {
		return err
	}
	// Birthday markers ("birthday:<key>:<day>") only matter on their day.
	_, err := s.db.ExecContext(ctx, `DELETE FROM meta WHERE k LIKE 'birthday:%' AND substr(k, -10) < ?`,
		now.AddDate(0, 0, -2).Format(DayFormat))
	return err
}

// Meta reads a small key/value setting.
func (s *Store) Meta(ctx context.Context, k string) (string, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT v FROM meta WHERE k=?`, k).Scan(&v)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return v, err
}

// SetMeta writes a small key/value setting.
func (s *Store) SetMeta(ctx context.Context, k, v string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO meta (k,v) VALUES (?,?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, k, v)
	return err
}

// SamplesSince returns every creature's per-minute points since t, oldest first.
func (s *Store) SamplesSince(ctx context.Context, since time.Time) (map[string][]Sample, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT key,ts,cpu,mem FROM samples WHERE ts>=? ORDER BY key, ts`, unix(since))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]Sample{}
	for rows.Next() {
		var k string
		var ts, mem int64
		var p Sample
		if err := rows.Scan(&k, &ts, &p.CPU, &mem); err != nil {
			return nil, err
		}
		p.Time, p.Mem = fromUnix(ts), uint64(mem)
		out[k] = append(out[k], p)
	}
	return out, rows.Err()
}

// Buckets returns every creature's samples since t grouped into buckets of
// the given size: CPU is the bucket's average, Mem its peak. Each point is
// stamped with the end of its bucket.
func (s *Store) Buckets(ctx context.Context, since time.Time, size time.Duration) (map[string][]Sample, error) {
	ms := size.Milliseconds()
	if ms <= 0 {
		ms = 1
	}
	rows, err := s.db.QueryContext(ctx, `SELECT key, ts/? AS b, AVG(cpu), MAX(mem) FROM samples WHERE ts>=?
		GROUP BY key, b ORDER BY key, b`, ms, unix(since))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]Sample{}
	for rows.Next() {
		var k string
		var b, mem int64
		var p Sample
		if err := rows.Scan(&k, &b, &p.CPU, &mem); err != nil {
			return nil, err
		}
		p.Time, p.Mem = fromUnix((b+1)*ms), uint64(mem)
		out[k] = append(out[k], p)
	}
	return out, rows.Err()
}

// JournalSince returns all entries since t, newest first, at most limit.
func (s *Store) JournalSince(ctx context.Context, since time.Time, limit int) ([]tank.Entry, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,ts,key,nickname,species,kind,severity,title,detail FROM journal
		WHERE ts>=? ORDER BY id DESC LIMIT ?`, unix(since), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []tank.Entry{}
	for rows.Next() {
		var e tank.Entry
		var ts int64
		if err := rows.Scan(&e.ID, &ts, &e.Key, &e.Nickname, &e.Species, &e.Kind, &e.Severity, &e.Title, &e.Detail); err != nil {
			return nil, err
		}
		e.Time = fromUnix(ts)
		out = append(out, e)
	}
	return out, rows.Err()
}

// StoredDiagnosis is an open diagnosis as persisted: the body is the
// keeper's JSON, opaque to the store.
type StoredDiagnosis struct {
	Key, Code string
	Since     time.Time
	Body      []byte
}

// LoadDiagnoses returns the open diagnoses remembered from last time.
func (s *Store) LoadDiagnoses(ctx context.Context) ([]StoredDiagnosis, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT key,code,since,body FROM diagnoses`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StoredDiagnosis
	for rows.Next() {
		var d StoredDiagnosis
		var since int64
		var body string
		if err := rows.Scan(&d.Key, &d.Code, &since, &body); err != nil {
			return nil, err
		}
		d.Since, d.Body = fromUnix(since), []byte(body)
		out = append(out, d)
	}
	return out, rows.Err()
}

// ReplaceDiagnoses stores exactly this set of open diagnoses.
func (s *Store) ReplaceDiagnoses(ctx context.Context, ds []StoredDiagnosis) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM diagnoses`); err != nil {
		return err
	}
	for _, d := range ds {
		if _, err := tx.ExecContext(ctx, `INSERT INTO diagnoses (key,code,since,body) VALUES (?,?,?,?)`,
			d.Key, d.Code, unix(d.Since), string(d.Body)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// DayFormat is how days are written in the daily table (local dates).
const DayFormat = "2006-01-02"

// Day is one creature's summary of one local day.
type Day struct {
	Key       string  `json:"-"`
	Day       string  `json:"day"`
	CPUAvg    float64 `json:"cpuAvg"`
	CPUPeak   float64 `json:"cpuPeak"`
	CPUNight  float64 `json:"cpuNight"` // average from midnight to 06:00
	CPUDay    float64 `json:"cpuDay"`   // average from 09:00 to 18:00
	MemAvg    uint64  `json:"memAvg"`
	MemPeak   uint64  `json:"memPeak"`
	UpMin     int     `json:"upMin"` // minutes it was up and sampled
	Incidents int     `json:"incidents"`
}

// IncidentKinds are the journal kinds counted as incidents in rollups.
var IncidentKinds = []string{tank.KindDied, tank.KindOverate, tank.KindRestarted, tank.KindFrantic}

// RollupDay summarises one local day (the one containing day, in day's
// location) from samples and the journal, and stores it. sampleEvery is the
// stats interval: samples are kept one a minute, so slower sampling means
// each one stands for more than a minute of uptime. Running it again
// replaces the day, so today can be rolled up as it goes.
func (s *Store) RollupDay(ctx context.Context, day time.Time, sampleEvery time.Duration) error {
	loc := day.Location()
	start := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, loc)
	end := start.AddDate(0, 0, 1)
	// Wall-clock hours, so the night and daytime windows stay put on the
	// 23- and 25-hour days when clocks change.
	at := func(h int) int64 { return unix(time.Date(start.Year(), start.Month(), start.Day(), h, 0, 0, 0, loc)) }
	perSample := max(1, int(sampleEvery/time.Minute))

	rows := map[string]*Day{}
	get := func(k string) *Day {
		d := rows[k]
		if d == nil {
			d = &Day{Key: k, Day: start.Format(DayFormat)}
			rows[k] = d
		}
		return d
	}
	q, err := s.db.QueryContext(ctx, `SELECT key, AVG(cpu), MAX(cpu), AVG(mem), MAX(mem), COUNT(*),
		AVG(CASE WHEN ts>=? AND ts<? THEN cpu END), AVG(CASE WHEN ts>=? AND ts<? THEN cpu END)
		FROM samples WHERE ts>=? AND ts<? GROUP BY key`, at(0), at(6), at(9), at(18), unix(start), unix(end))
	if err != nil {
		return err
	}
	for q.Next() {
		var k string
		var avg, peak, memAvg float64
		var memPeak int64
		var n int
		var night, daytime sql.NullFloat64
		if err := q.Scan(&k, &avg, &peak, &memAvg, &memPeak, &n, &night, &daytime); err != nil {
			q.Close()
			return err
		}
		d := get(k)
		d.CPUAvg, d.CPUPeak, d.MemAvg, d.MemPeak = avg, peak, uint64(memAvg), uint64(memPeak)
		d.UpMin = min(n*perSample, 24*60)
		d.CPUNight, d.CPUDay = night.Float64, daytime.Float64
	}
	q.Close()
	if err := q.Err(); err != nil {
		return err
	}
	q, err = s.db.QueryContext(ctx, `SELECT key, COUNT(*) FROM journal WHERE ts>=? AND ts<? AND key<>''
		AND kind IN (?,?,?,?) GROUP BY key`, unix(start), unix(end),
		IncidentKinds[0], IncidentKinds[1], IncidentKinds[2], IncidentKinds[3])
	if err != nil {
		return err
	}
	for q.Next() {
		var k string
		var n int
		if err := q.Scan(&k, &n); err != nil {
			q.Close()
			return err
		}
		get(k).Incidents = n
	}
	q.Close()
	if err := q.Err(); err != nil {
		return err
	}
	// How long Tidepool itself was watching that day: minutes with any
	// sample at all. Uptime is measured against this, so the hours before
	// Tidepool was installed, or while it was down, don't count against
	// anyone.
	var watched int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(DISTINCT ts/60000) FROM samples WHERE ts>=? AND ts<?`,
		unix(start), unix(end)).Scan(&watched); err != nil {
		return err
	}
	if watched > 0 {
		if _, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO watched (day, minutes) VALUES (?, ?)`,
			start.Format(DayFormat), min(watched*perSample, 24*60)); err != nil {
			return err
		}
	}
	// A creature with incidents but no samples that day (it was down, or
	// its samples have aged out) keeps whatever stats the day already has.
	days := make([]Day, 0, len(rows))
	for _, d := range rows {
		if d.UpMin == 0 && d.CPUPeak == 0 && d.MemPeak == 0 {
			if _, err := s.db.ExecContext(ctx, `INSERT INTO daily
				(key,day,cpu_avg,cpu_peak,cpu_night,cpu_day,mem_avg,mem_peak,up_min,incidents) VALUES (?,?,0,0,0,0,0,0,0,?)
				ON CONFLICT(key,day) DO UPDATE SET incidents=excluded.incidents`, d.Key, d.Day, d.Incidents); err != nil {
				return err
			}
			continue
		}
		days = append(days, *d)
	}
	return s.PutDays(ctx, days)
}

// PutDays stores daily summaries, replacing any for the same creature and day.
func (s *Store) PutDays(ctx context.Context, days []Day) error {
	if len(days) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.PrepareContext(ctx, `INSERT OR REPLACE INTO daily
		(key,day,cpu_avg,cpu_peak,cpu_night,cpu_day,mem_avg,mem_peak,up_min,incidents) VALUES (?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, d := range days {
		if _, err := stmt.ExecContext(ctx, d.Key, d.Day, d.CPUAvg, d.CPUPeak, d.CPUNight, d.CPUDay,
			int64(d.MemAvg), int64(d.MemPeak), d.UpMin, d.Incidents); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Watched returns, by day (DayFormat) from sinceDay on, how many minutes
// Tidepool was watching the tank.
func (s *Store) Watched(ctx context.Context, sinceDay string) (map[string]int, error) {
	// Days rolled up before the watched table existed have no row; the
	// longest any creature was up that day is a fair floor for how long
	// Tidepool was watching (it saw them up for that long).
	rows, err := s.db.QueryContext(ctx, `
		SELECT day, minutes FROM watched WHERE day>=?1
		UNION ALL
		SELECT day, MAX(up_min) FROM daily
		WHERE day>=?1 AND day NOT IN (SELECT day FROM watched)
		GROUP BY day`, sinceDay)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var d string
		var m int
		if err := rows.Scan(&d, &m); err != nil {
			return nil, err
		}
		out[d] = m
	}
	return out, rows.Err()
}

// Days returns daily summaries from sinceDay (inclusive, DayFormat) on,
// oldest first, by creature. An empty key means every creature.
func (s *Store) Days(ctx context.Context, key, sinceDay string) (map[string][]Day, error) {
	q := `SELECT key,day,cpu_avg,cpu_peak,cpu_night,cpu_day,mem_avg,mem_peak,up_min,incidents
		FROM daily WHERE day>=?`
	args := []any{sinceDay}
	if key != "" {
		q += ` AND key=?`
		args = append(args, key)
	}
	rows, err := s.db.QueryContext(ctx, q+` ORDER BY key, day`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]Day{}
	for rows.Next() {
		var d Day
		var memAvg, memPeak int64
		if err := rows.Scan(&d.Key, &d.Day, &d.CPUAvg, &d.CPUPeak, &d.CPUNight, &d.CPUDay, &memAvg, &memPeak, &d.UpMin, &d.Incidents); err != nil {
			return nil, err
		}
		d.MemAvg, d.MemPeak = uint64(memAvg), uint64(memPeak)
		out[d.Key] = append(out[d.Key], d)
	}
	return out, rows.Err()
}

// MoodPoint is the tank's water clarity at a moment.
type MoodPoint struct {
	Time  time.Time `json:"t"`
	Score int       `json:"score"`
}

// AddMood records the water clarity (kept as long as the journal).
func (s *Store) AddMood(ctx context.Context, t time.Time, score int) error {
	_, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO moods (ts,score) VALUES (?,?)`, unix(t.Truncate(time.Minute)), score)
	return err
}

// Moods returns water clarity readings in [from, to), oldest first.
func (s *Store) Moods(ctx context.Context, from, to time.Time) ([]MoodPoint, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT ts,score FROM moods WHERE ts>=? AND ts<? ORDER BY ts`, unix(from), unix(to))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MoodPoint{}
	for rows.Next() {
		var ms int64
		var p MoodPoint
		if err := rows.Scan(&ms, &p.Score); err != nil {
			return nil, err
		}
		p.Time = fromUnix(ms)
		out = append(out, p)
	}
	return out, rows.Err()
}

// JournalBetween returns entries in [from, to), oldest first.
func (s *Store) JournalBetween(ctx context.Context, from, to time.Time, limit int) ([]tank.Entry, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,ts,key,nickname,species,kind,severity,title,detail
		FROM journal WHERE ts>=? AND ts<? ORDER BY ts, id LIMIT ?`, unix(from), unix(to), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []tank.Entry{}
	for rows.Next() {
		var e tank.Entry
		var ms int64
		if err := rows.Scan(&e.ID, &ms, &e.Key, &e.Nickname, &e.Species, &e.Kind, &e.Severity, &e.Title, &e.Detail); err != nil {
			return nil, err
		}
		e.Time = fromUnix(ms)
		out = append(out, e)
	}
	return out, rows.Err()
}

// FirstEntry is the time of the oldest journal entry (zero if none): the
// tank's first day, for numbering newspaper issues.
func (s *Store) FirstEntry(ctx context.Context) (time.Time, error) {
	var ms sql.NullInt64
	if err := s.db.QueryRowContext(ctx, `SELECT MIN(ts) FROM journal`).Scan(&ms); err != nil {
		return time.Time{}, err
	}
	return fromUnix(ms.Int64), nil
}
