package main

import (
	"encoding/gob"
	"encoding/json"
	"flag"
	"math/rand"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/kubeforge-io/planespotter/hack/internal/project"
)

var (
	reUUID  = regexp.MustCompile(`[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}`)
	reTime  = regexp.MustCompile(`\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:\d{2})`)
	reQuote = regexp.MustCompile(`'[^']*/[^']*'|"arn:[^"]*"|arn:[A-Za-z0-9:/_\-.]+`)
	reKV    = regexp.MustCompile(`(?i)\b(request ?id|host ?id|trace ?id)(:|=)\s*[^\s,]+`)
	reZone  = regexp.MustCompile(`\b([a-z]{2}-[a-z]+-\d)[a-z]\b`)
	reToken = regexp.MustCompile(`\b[A-Za-z0-9]*\d[A-Za-z0-9]{7,}\b|\b\d{4,}\b`)
)

// normalize strips what differs between two instances of the same error:
// UUIDs, timestamps, ARNs and resource paths, long identifiers and numbers.
// It is the prototype of the error-cluster key.
func normalize(msg string) string {
	msg = reUUID.ReplaceAllString(msg, "<uuid>")
	msg = reTime.ReplaceAllString(msg, "<time>")
	msg = reQuote.ReplaceAllString(msg, "<resource>")
	msg = reKV.ReplaceAllString(msg, "$1$2 <id>")
	msg = reZone.ReplaceAllString(msg, "$1<zone>")
	return reToken.ReplaceAllString(msg, "<id>")
}

type storeResult struct {
	Objects int `json:"objects"`
	// Snapshot is the warm-restart path: every projection written to and read
	// back from the store.
	Snapshot struct {
		SQLiteWriteMs float64 `json:"sqlite_write_ms"`
		SQLiteReadMs  float64 `json:"sqlite_read_ms"`
		SQLiteMiB     float64 `json:"sqlite_mib"`
		GobWriteMs    float64 `json:"gob_file_write_ms"`
		GobReadMs     float64 `json:"gob_file_read_ms"`
		GobMiB        float64 `json:"gob_file_mib"`
	} `json:"snapshot"`
	// History is condition transitions with a retention window.
	History struct {
		Rows             int         `json:"rows"`
		DistinctMessages int         `json:"distinct_raw_messages"`
		DistinctClusters int         `json:"distinct_normalized_messages"`
		RawBytesPerRow   float64     `json:"bytes_per_row_raw_message"`
		NormBytesPerRow  float64     `json:"bytes_per_row_normalized"`
		InsertRowsPerSec float64     `json:"insert_rows_per_sec"`
		BatchOf200       percentiles `json:"commit_batch_of_200"`
		ObjectHistory    percentiles `json:"history_for_one_object"`
		RetentionMs      float64     `json:"delete_oldest_10pct_ms"`
	} `json:"history"`
}

// runStore measures what the embedded store costs for the two things only a
// store can give: warm restarts and condition history.
func runStore(args []string) error {
	fs := flag.NewFlagSet("store", flag.ExitOnError)
	dump := fs.String("dump", "projections.gob", "projections written by bench ingest -dump")
	dir := fs.String("dir", os.TempDir(), "directory for the store files")
	rows := fs.Int("transitions", 1_000_000, "condition transitions to insert")
	out := fs.String("out", "", "write the JSON result to this file")
	fs.Parse(args)
	objs, err := loadDump(*dump)
	if err != nil {
		return err
	}
	var res storeResult
	res.Objects = len(objs)

	// ---- snapshot ----
	db, path, err := openDB(*dir, "snapshot.db")
	if err != nil {
		return err
	}
	if _, err := db.Exec(`CREATE TABLE snap(uid TEXT PRIMARY KEY, body BLOB) WITHOUT ROWID`); err != nil {
		return err
	}
	start := time.Now()
	tx, _ := db.Begin()
	ins, _ := tx.Prepare(`INSERT INTO snap VALUES(?,?)`)
	for i := range objs {
		b, _ := json.Marshal(&objs[i])
		if _, err := ins.Exec(objs[i].UID, b); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	res.Snapshot.SQLiteWriteMs = float64(time.Since(start).Milliseconds())
	res.Snapshot.SQLiteMiB = dbSizeMiB(db, path)
	start = time.Now()
	r, err := db.Query(`SELECT body FROM snap`)
	if err != nil {
		return err
	}
	n := 0
	for r.Next() {
		var b []byte
		var o project.Obj
		r.Scan(&b)
		if err := json.Unmarshal(b, &o); err != nil {
			return err
		}
		n++
	}
	r.Close()
	res.Snapshot.SQLiteReadMs = float64(time.Since(start).Milliseconds())
	db.Close()

	gobPath := filepath.Join(*dir, "snapshot.gob")
	start = time.Now()
	f, err := os.Create(gobPath)
	if err != nil {
		return err
	}
	if err := gob.NewEncoder(f).Encode(objs); err != nil {
		return err
	}
	f.Sync()
	f.Close()
	res.Snapshot.GobWriteMs = float64(time.Since(start).Milliseconds())
	if st, err := os.Stat(gobPath); err == nil {
		res.Snapshot.GobMiB = mib(uint64(st.Size()))
	}
	start = time.Now()
	if _, err := loadDump(gobPath); err != nil {
		return err
	}
	res.Snapshot.GobReadMs = float64(time.Since(start).Milliseconds())

	// ---- history ----
	// Transitions are drawn from the cluster's own objects. Every error
	// message gets fresh identifiers, as a provider would produce.
	rnd := rand.New(rand.NewSource(3))
	var failing []int
	for i := range objs {
		if objs[i].Synced.Message != "" {
			failing = append(failing, i)
		}
	}
	type transition struct {
		ts     int64
		uid    string
		typ    int
		status int
		reason string
		msg    string
	}
	gen := func(i int) transition {
		o := &objs[rnd.Intn(len(objs))]
		t := transition{ts: int64(1_700_000_000 + i), uid: o.UID, typ: i % 2, status: rnd.Intn(2), reason: "ReconcileSuccess"}
		if t.status == 0 && len(failing) > 0 {
			t.reason = "ReconcileError"
			t.msg = reUUID.ReplaceAllStringFunc(objs[failing[rnd.Intn(len(failing))]].Synced.Message, func(string) string {
				b := make([]byte, 36)
				for j := range b {
					b[j] = "0123456789abcdef"[rnd.Intn(16)]
				}
				b[8], b[13], b[18], b[23] = '-', '-', '-', '-'
				return string(b)
			})
		}
		return t
	}
	res.History.Rows = *rows
	raw, clusters := map[string]struct{}{}, map[string]struct{}{}
	for _, variant := range []string{"raw", "normalized"} {
		db, path, err := openDB(*dir, "history-"+variant+".db")
		if err != nil {
			return err
		}
		if _, err := db.Exec(`CREATE TABLE messages(id INTEGER PRIMARY KEY, text TEXT UNIQUE);
			CREATE TABLE transitions(id INTEGER PRIMARY KEY, ts INT, uid TEXT, type INT, status INT, reason TEXT, msg TEXT, msg_id INT);
			CREATE INDEX t_obj ON transitions(uid, ts);
			CREATE INDEX t_ts ON transitions(ts);`); err != nil {
			return err
		}
		rnd = rand.New(rand.NewSource(3))
		var batches lat
		start := time.Now()
		for i := 0; i < *rows; {
			bs := time.Now()
			tx, _ := db.Begin()
			insT, _ := tx.Prepare(`INSERT INTO transitions(ts, uid, type, status, reason, msg, msg_id) VALUES(?,?,?,?,?,?,?)`)
			for j := 0; j < 200 && i < *rows; j, i = j+1, i+1 {
				t := gen(i)
				var msg any
				var msgID any
				if t.msg != "" && variant == "raw" {
					msg = t.msg
					raw[t.msg] = struct{}{}
				} else if t.msg != "" {
					norm := normalize(t.msg)
					clusters[norm] = struct{}{}
					if _, err := tx.Exec(`INSERT OR IGNORE INTO messages(text) VALUES(?)`, norm); err != nil {
						return err
					}
					var id int64
					if err := tx.QueryRow(`SELECT id FROM messages WHERE text = ?`, norm).Scan(&id); err != nil {
						return err
					}
					msgID = id
				}
				if _, err := insT.Exec(t.ts, t.uid, t.typ, t.status, t.reason, msg, msgID); err != nil {
					return err
				}
			}
			if err := tx.Commit(); err != nil {
				return err
			}
			batches.add(time.Since(bs))
		}
		el := time.Since(start)
		size := dbSizeMiB(db, path)
		perRow := round(size * (1 << 20) / float64(*rows))
		if variant == "raw" {
			res.History.RawBytesPerRow = perRow
		} else {
			res.History.NormBytesPerRow = perRow
			res.History.InsertRowsPerSec = round(float64(*rows) / el.Seconds())
			res.History.BatchOf200 = batches.report()
			var q lat
			for i := 0; i < 2000; i++ {
				uid := objs[rnd.Intn(len(objs))].UID
				qs := time.Now()
				r, err := db.Query(`SELECT t.ts, t.type, t.status, t.reason, m.text FROM transitions t LEFT JOIN messages m ON m.id = t.msg_id
					WHERE t.uid = ? ORDER BY t.ts DESC LIMIT 50`, uid)
				if err != nil {
					return err
				}
				for r.Next() {
				}
				r.Close()
				q.add(time.Since(qs))
			}
			res.History.ObjectHistory = q.report()
			ds := time.Now()
			if _, err := db.Exec(`DELETE FROM transitions WHERE ts < ?`, 1_700_000_000+*rows/10); err != nil {
				return err
			}
			res.History.RetentionMs = float64(time.Since(ds).Milliseconds())
		}
		db.Close()
	}
	res.History.DistinctMessages, res.History.DistinctClusters = len(raw), len(clusters)
	_ = n
	return emit(*out, res)
}
