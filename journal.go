package main

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"quoteflow/internal/eval"
	"quoteflow/internal/observe"
)

// RunRecord is an allowlist. Customer text, model payloads, passwords, cookies
// and API keys have no place in the technical journal. Labels and identifiers
// are supplied by server code; the journal never serializes arbitrary requests.
type RunRecord struct {
	Routing string `json:"routing,omitempty"`
	observe.Trace
	Comparison    *eval.Comparison   `json:"comparison,omitempty"`
	Recovered     bool               `json:"recovered,omitempty"`
	Committed     bool               `json:"committed,omitempty"`
	Evaluation    *evaluationSummary `json:"evaluation,omitempty"`
	ActorID       string             `json:"actorId,omitempty"`
	ActorRole     string             `json:"actorRole,omitempty"`
	CustomerID    string             `json:"customerId,omitempty"`
	QuoteID       string             `json:"quoteId,omitempty"`
	MessageID     string             `json:"messageId,omitempty"`
	OrderID       string             `json:"orderId,omitempty"`
	Version       int                `json:"version,omitempty"`
	Engine        string             `json:"engine,omitempty"`
	Provider      string             `json:"provider,omitempty"`
	Model         string             `json:"model,omitempty"`
	Effort        string             `json:"effort,omitempty"`
	HTTPStatus    int                `json:"httpStatus"`
	Mode          string             `json:"mode,omitempty"`
	ItemCount     int                `json:"itemCount"`
	QuestionCount int                `json:"questionCount"`
	WarningCount  int                `json:"warningCount"`
	TotalFen      int64              `json:"totalFen"`
	ParentTraceID string             `json:"parentTraceId,omitempty"`
	Action        string             `json:"action,omitempty"`
}
type journal struct {
	path  string
	db    *sql.DB
	mu    sync.Mutex
	ready bool
	locks sync.Map // per-team RWMutex, no file is shared by different teams
}

func newJournal(s *Store) *journal { return &journal{path: s.path + ".traces", db: s.db} }

const maxJournalLine = 256 << 10

var teamKeyRE = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,80}$`)
var dayFileRE = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}\.jsonl$`)
var traceKeyRE = regexp.MustCompile(`^[a-f0-9]{32}$`)
var errJournal = errors.New("运行记录暂时不可用，请检查存储。")

func validJournalTeam(team string) bool { return teamKeyRE.MatchString(team) && filepath.IsLocal(team) }
func (r RunRecord) valid() bool {
	return traceKeyRE.MatchString(r.ID) && !r.StartedAt.IsZero() && r.Operation != "" && r.Status != ""
}

func (j *journal) teamLock(team string) *sync.RWMutex {
	v, _ := j.locks.LoadOrStore(team, &sync.RWMutex{})
	return v.(*sync.RWMutex)
}

// Creation is retried after a transient database error.
func (j *journal) ensureTable(ctx context.Context) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.ready {
		return nil
	}
	_, err := j.db.ExecContext(ctx, `
 CREATE TABLE IF NOT EXISTS quoteflow_traces (
    team_id TEXT NOT NULL, trace_id TEXT NOT NULL, started_at TIMESTAMPTZ NOT NULL,
    status TEXT NOT NULL, operation TEXT NOT NULL, payload JSONB NOT NULL,
    PRIMARY KEY(team_id,trace_id));
 CREATE INDEX IF NOT EXISTS quoteflow_trace_time ON quoteflow_traces(team_id,started_at DESC,trace_id DESC);
 CREATE INDEX IF NOT EXISTS quoteflow_trace_filter ON quoteflow_traces(team_id,status,operation,started_at DESC);`)
	j.ready = err == nil
	return err
}

// recover fills a missing record from the durable queue. An original or an
// earlier recovery always wins, even when the queued copy has fewer details.
func (j *journal) recover(team string, r RunRecord) error {
	r.Recovered = true
	return j.append(team, r)
}

func (j *journal) append(team string, r RunRecord) error {
	if !validJournalTeam(team) || !r.valid() {
		return errJournal
	}
	b, err := json.Marshal(r)
	if err != nil || len(b)+1 > maxJournalLine {
		return errJournal
	}
	if j.db != nil {
		// The request may already have been cancelled by the client.
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := j.ensureTable(ctx); err != nil {
			return err
		}
		query := `INSERT INTO quoteflow_traces(team_id,trace_id,started_at,status,operation,payload)
      VALUES($1,$2,$3,$4,$5,$6)`
		if r.Recovered {
			query += " ON CONFLICT (team_id,trace_id) DO NOTHING"
		}
		_, err = j.db.ExecContext(ctx, query, team, r.ID, r.StartedAt, r.Status, r.Operation, string(b))
		return err
	}
	lock := j.teamLock(team)
	lock.Lock()
	defer lock.Unlock()
	if r.Recovered {
		// The same lock covers lookup and append. Include older day files so
		// a timestamp difference cannot cause duplicates across midnight.
		found := false
		_, err := j.scanLocked(context.Background(), team, func(saved RunRecord) bool {
			found = saved.ID == r.ID
			return found
		})
		if err != nil || found {
			return err
		}
	}
	dir := filepath.Join(j.path, team)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	path := filepath.Join(dir, r.StartedAt.In(zone).Format(ymd)+".jsonl")
	return writeJournalLine(path, b)
}

func writeJournalLine(path string, b []byte) (err error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_APPEND, 0600)
	if err != nil {
		return err
	}
	defer func() {
		if e := f.Close(); err == nil {
			err = e
		}
	}()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	// A previous crash may have left a partial record. Terminate the fragment
	// before appending, preserving it for diagnostics without losing the next run.
	if st.Size() > 0 {
		var last [1]byte
		if _, err = f.ReadAt(last[:], st.Size()-1); err != nil {
			return err
		}
		if last[0] != '\n' {
			b = append([]byte{'\n'}, b...)
		}
	}
	if _, err = f.Write(append(b, '\n')); err != nil {
		return err
	}
	return f.Sync()
}

// Scan newest days first. Oversized or damaged lines count individually and
// do not prevent access to subsequent records. Only summaries survive a visit.
func (j *journal) scan(ctx context.Context, team string, visit func(RunRecord) bool) (int, error) {
	if !validJournalTeam(team) {
		return 0, errJournal
	}
	lock := j.teamLock(team)
	lock.RLock()
	defer lock.RUnlock()
	return j.scanLocked(ctx, team, visit)
}

// Caller validates the team key and holds at least its read lock.
func (j *journal) scanLocked(ctx context.Context, team string, visit func(RunRecord) bool) (int, error) {
	dir := filepath.Join(j.path, team)
	files, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	skipped := 0
	rd := bufio.NewReaderSize(nil, maxJournalLine)
	for i := len(files) - 1; i >= 0; i-- {
		file := files[i]
		if !file.Type().IsRegular() || !dayFileRE.MatchString(file.Name()) {
			continue
		}
		f, err := os.Open(filepath.Join(dir, file.Name()))
		if err != nil {
			return skipped, err
		}
		rd.Reset(f)
		bad, stop, err := scanJournalLines(ctx, rd, visit)
		skipped += bad
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		if stop || err != nil {
			return skipped, err
		}
	}
	return skipped, nil
}

func scanJournalLines(ctx context.Context, rd *bufio.Reader, visit func(RunRecord) bool) (int, bool, error) {
	skipped := 0
	for {
		if err := ctx.Err(); err != nil {
			return skipped, false, err
		}
		raw, err := rd.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) {
			skipped++
			for errors.Is(err, bufio.ErrBufferFull) {
				_, err = rd.ReadSlice('\n')
			}
		} else if len(raw) > 0 {
			var r RunRecord
			if json.Unmarshal(raw, &r) != nil || !r.valid() {
				skipped++
			} else if visit(r) {
				return skipped, true, nil
			}
		}
		if errors.Is(err, io.EOF) {
			return skipped, false, nil
		}
		if err != nil {
			return skipped, false, err
		}
	}
}

func (j *journal) get(team, id string) (RunRecord, error) {
	var out RunRecord
	if !validJournalTeam(team) || !traceKeyRE.MatchString(id) {
		return out, sql.ErrNoRows
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if j.db != nil {
		if err := j.ensureTable(ctx); err != nil {
			return out, err
		}
		var b []byte
		if err := j.db.QueryRowContext(ctx, `SELECT payload FROM quoteflow_traces WHERE team_id=$1 AND trace_id=$2`, team, id).Scan(&b); err != nil {
			return out, err
		}
		if err := json.Unmarshal(b, &out); err != nil || out.ID != id || !out.valid() {
			return RunRecord{}, errJournal
		}
		return out, nil
	}
	_, err := j.scan(ctx, team, func(r RunRecord) bool {
		if r.ID != id {
			return false
		}
		out = r
		return true
	})
	if err != nil {
		return out, err
	}
	if out.ID == "" {
		return out, sql.ErrNoRows
	}
	return out, nil
}

type journalPage struct {
	PendingTraces int         `json:"pendingTraces"`
	Items         []RunRecord `json:"items"`
	Total         int         `json:"total"`
	Skipped       int         `json:"skipped"`
	Page          int         `json:"page"`
	Limit         int         `json:"limit"`
}
type journalFilter struct{ query, status, operation string }

func (q journalFilter) match(r RunRecord) bool {
	if (q.status != "" && q.status != r.Status) || (q.operation != "" && q.operation != r.Operation) {
		return false
	}
	if q.query == "" {
		return true
	}
	for _, key := range []string{r.ID, r.ParentTraceID, r.ActorID, r.QuoteID, r.OrderID, r.MessageID, r.CustomerID, r.Code} {
		if strings.Contains(strings.ToLower(key), q.query) {
			return true
		}
	}
	return false
}

func (j *journal) filesPage(ctx context.Context, team string, q journalFilter, p *journalPage) error {
	var matches []RunRecord
	skipped, err := j.scan(ctx, team, func(r RunRecord) bool {
		if q.match(r) {
			r.Spans = nil
			r.Evaluation = nil
			r.Comparison = nil
			matches = append(matches, r)
		}
		return false
	})
	if err != nil {
		return err
	}
	p.Skipped, p.Total = skipped, len(matches)
	slices.SortFunc(matches, func(a, b RunRecord) int {
		if d := b.StartedAt.Compare(a.StartedAt); d != 0 {
			return d
		}
		return strings.Compare(b.ID, a.ID)
	})
	start := min(p.Total, (p.Page-1)*p.Limit)
	p.Items = append(p.Items, matches[start:min(start+p.Limit, p.Total)]...)
	return nil
}

// A single transaction keeps count and page consistent during concurrent runs.
// strpos avoids treating a search for "_" or "%" as a SQL pattern.
func (j *journal) dbPage(ctx context.Context, team string, q journalFilter, p *journalPage) error {
	if err := j.ensureTable(ctx); err != nil {
		return err
	}
	tx, err := j.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	const where = ` FROM quoteflow_traces WHERE team_id=$1 AND ($2='' OR status=$2)
 AND ($3='' OR operation=$3) AND ($4='' OR strpos(lower(concat_ws(chr(31),trace_id,
 payload->>'parentTraceId',payload->>'actorId',payload->>'quoteId',payload->>'orderId',payload->>'messageId',payload->>'customerId',payload->>'code')),$4)>0)`
	args := []any{team, q.status, q.operation, q.query}
	if err = tx.QueryRowContext(ctx, "SELECT count(*)"+where, args...).Scan(&p.Total); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, "SELECT payload-'spans'-'evaluation'-'comparison'"+where+" ORDER BY started_at DESC,trace_id DESC LIMIT $5 OFFSET $6", append(args, p.Limit, (p.Page-1)*p.Limit)...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var b []byte
		if err = rows.Scan(&b); err != nil {
			return err
		}
		var r RunRecord
		if json.Unmarshal(b, &r) != nil || !r.valid() {
			p.Skipped++
			continue
		}
		p.Items = append(p.Items, r)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	return tx.Commit()
}

func (j *journal) list(c *gin.Context) {
	team := scope(c).actor.TeamID
	q := journalFilter{strings.ToLower(strings.TrimSpace(c.Query("query"))), c.Query("status"), c.Query("operation")}
	page, ep := strconv.Atoi(c.DefaultQuery("page", "1"))
	limit, el := strconv.Atoi(c.DefaultQuery("limit", "25"))
	if ep != nil || el != nil || page < 1 || page > 1000000 || limit < 1 || limit > 100 || len(q.query) > 256 || len(q.status) > 32 || len(q.operation) > 64 || strings.ContainsAny(q.query+q.status+q.operation, "\x00\x1f") {
		c.AbortWithStatusJSON(400, gin.H{"error": "请检查查询条件和页码，每页可查询 1 到 100 条。"})
		return
	}
	p := journalPage{Items: []RunRecord{}, Page: page, Limit: limit}
	p.PendingTraces = c.GetInt("pendingTraces")
	ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
	defer cancel()
	var err error
	if j.db != nil {
		err = j.dbPage(ctx, team, q, &p)
	} else {
		err = j.filesPage(ctx, team, q, &p)
	}
	if err != nil {
		c.AbortWithStatusJSON(503, gin.H{"error": errJournal.Error()})
		return
	}
	c.JSON(http.StatusOK, p)
}
func (j *journal) detail(c *gin.Context) {
	r, err := j.get(scope(c).actor.TeamID, c.Param("id"))
	if errors.Is(err, sql.ErrNoRows) {
		c.AbortWithStatusJSON(404, gin.H{"error": "未找到运行记录。"})
		return
	}
	if err != nil {
		c.AbortWithStatusJSON(503, gin.H{"error": errJournal.Error()})
		return
	}
	c.JSON(http.StatusOK, r)
}
