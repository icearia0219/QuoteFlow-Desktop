package main

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	_ "github.com/lib/pq"
	"quoteflow/internal/domain"
)

type Entry struct {
	OrderID       string        `json:"orderId,omitempty"`
	SourceTraceID string        `json:"sourceTraceId,omitempty"`
	TraceID       string        `json:"traceId,omitempty"`
	ActorID       string        `json:"actorId,omitempty"`
	ActorName     string        `json:"actorName,omitempty"`
	ActorRole     string        `json:"actorRole,omitempty"`
	ID            string        `json:"id"`
	At            string        `json:"at"`
	Action        string        `json:"action"`
	QuoteID       string        `json:"quoteId"`
	CustomerID    string        `json:"customerId"`
	Message       string        `json:"message"`
	Trace         []domain.Step `json:"trace"`
	Engine        string        `json:"engine"`
}

// Store-only fields belong to the store, never to the shared /state response.
// The explicit wire type keeps older plain workspace files readable.
type storedWorkspace struct {
	AssistEnabled  bool                     `json:"assistEnabled,omitempty"`
	AssistDisabled bool                     `json:"assistDisabled,omitempty"`
	Preferences    []preference             `json:"preferences,omitempty"`
	Conversations  map[string]*conversation `json:"conversations,omitempty"`
	Reminders      reminderState            `json:"reminders,omitempty"`
	Channels       channelBook              `json:"channelBook,omitempty"`
	Chats          chatBook                 `json:"chats,omitempty"`
	Workspace
	Stock   stockLedger       `json:"stockLedger,omitempty"`
	Pending []RunRecord       `json:"pendingTraces,omitempty"`
	Open    []inquirySnapshot `json:"openInquiries,omitempty"`
}

type Workspace struct {
	assistEnabled, assistDisabled bool
	preferences                   []preference
	conversations                 map[string]*conversation
	reminders                     reminderState
	channels                      channelBook
	chats                         chatBook
	CollectionPlans               map[string]CollectionPlan `json:"collectionPlans,omitempty"`
	stock                         stockLedger
	pending                       []RunRecord
	open                          []inquirySnapshot
	Products                      []domain.Product  `json:"products"`
	Customers                     []domain.Customer `json:"customers"`
	Messages                      []inboxMessage    `json:"messages,omitempty"`
	Orders                        []domain.Order    `json:"orders"`
	Quotes                        []domain.Quote    `json:"quotes"`
	History                       []domain.Quote    `json:"history"`
	Logs                          []Entry           `json:"logs"`
	Demo                          bool              `json:"demo"`
	Revision                      int               `json:"revision"`
}

type Store struct {
	reminderHealth reminderHealth
	chatUpdates    chan struct{}
	// Both maps are protected by mu. Persisted records are authoritative.
	sending   map[string]bool
	delivered map[string]bool
	mu        sync.Mutex
	// Readers do not take mu. On Windows an open snapshot handle can
	// prevent the atomic rename, so exclude readers just during the swap.
	fileMu sync.RWMutex
	path   string
	db     *sql.DB
	team   string
}

func id(prefix string) string {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		panic(err)
	}
	return prefix + hex.EncodeToString(buf)
}

const ymd = "2006-01-02"

var zone = time.FixedZone("CST", 8*3600)

func now() time.Time   { return time.Now().In(zone) }
func day(n int) string { return now().AddDate(0, 0, n).Format(ymd) }

func (w *Workspace) log(q domain.Quote, action, message string, trace []domain.Step, engine string) {
	if trace == nil {
		trace = []domain.Step{}
	}
	e := Entry{ID: id("log"), At: now().Format(time.RFC3339), Action: action, QuoteID: q.ID, CustomerID: q.CustomerID, Message: message, Trace: trace, Engine: engine}
	w.Logs = append([]Entry{e}, w.Logs...)
}

func (w *Workspace) attribute(m Member) {
	w.Logs[0].ActorID = m.ID
	w.Logs[0].ActorName = m.Name
	w.Logs[0].ActorRole = m.Role
}

func openStore(path, dsn string, demo bool) (*Store, error) {
	s := &Store{path: path}
	var err error
	if dsn != "" {
		s.db, err = sql.Open("postgres", dsn)
		if err != nil {
			return nil, err
		}
		_, err = s.db.Exec("CREATE TABLE IF NOT EXISTS quoteflow_workspace (id INTEGER PRIMARY KEY, revision INTEGER NOT NULL, payload JSONB NOT NULL)")
		if err != nil {
			return nil, err
		}
	} else if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	_, err = s.read()
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, sql.ErrNoRows) {
		w := seed(demo)
		err = s.persist(&w)
	}
	return s, err
}

// Each transaction edits a private snapshot. Failed validations never mutate live data.
func (s *Store) read() (Workspace, error) {
	var w Workspace
	var data []byte
	var err error
	if s.team != "" {
		err = s.db.QueryRow("SELECT payload FROM quoteflow_team_workspace WHERE id=$1", s.team).Scan(&data)
	} else if s.db != nil {
		err = s.db.QueryRow("SELECT payload FROM quoteflow_workspace WHERE id=1").Scan(&data)
	} else {
		s.fileMu.RLock()
		data, err = os.ReadFile(s.path)
		s.fileMu.RUnlock()
	}
	if err != nil {
		return w, err
	}
	var disk storedWorkspace
	if err = json.Unmarshal(data, &disk); err != nil {
		return w, err
	}
	w = disk.Workspace
	w.chats = disk.Chats
	w.preferences = disk.Preferences
	w.assistEnabled, w.assistDisabled = disk.AssistEnabled, disk.AssistDisabled
	w.conversations = disk.Conversations
	w.reminders = disk.Reminders
	w.channels = disk.Channels
	if w.Orders == nil {
		w.Orders = []domain.Order{}
	}
	w.open, w.pending, w.stock = disk.Open, disk.Pending, disk.Stock
	return w, nil
}

var stale = errors.New("数据已更新，请刷新后核对最新版本")

func (s *Store) persist(w *Workspace) error {
	w.Revision++
	data, err := json.Marshal(storedWorkspace{Workspace: *w, Reminders: w.reminders, Channels: w.channels, Chats: w.chats, Pending: w.pending, Open: w.open, Stock: w.stock, Preferences: w.preferences, Conversations: w.conversations, AssistEnabled: w.assistEnabled, AssistDisabled: w.assistDisabled})
	if err != nil {
		return err
	}
	if s.team != "" {
		return s.persistTeam(w, data)
	}
	if s.db != nil {
		res, err := s.db.Exec("INSERT INTO quoteflow_workspace(id,revision,payload) VALUES(1,$1,$2) ON CONFLICT (id) DO UPDATE SET revision=EXCLUDED.revision,payload=EXCLUDED.payload WHERE quoteflow_workspace.revision=$3", w.Revision, string(data), w.Revision-1)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err == nil && n != 1 {
			return stale
		}
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.path), ".qf-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.Write(data); err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	s.fileMu.Lock()
	defer s.fileMu.Unlock()
	return os.Rename(tmp.Name(), s.path)
}
func (s *Store) update(fn func(*Workspace) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	w, err := s.read()
	if err != nil {
		return fmt.Errorf("读取工作区失败，请检查存储")
	}
	if err = fn(&w); err != nil {
		return err
	}
	if err = s.persist(&w); err != nil && !errors.Is(err, stale) {
		return errors.New("保存失败，请检查存储和可用空间")
	}
	return err
}
func (w Workspace) customer(key string) (domain.Customer, bool) {
	for _, c := range w.Customers {
		if c.ID == key {
			return c, true
		}
	}
	return domain.Customer{}, false
}
func (w Workspace) quote(key string) (int, domain.Quote) {
	for i, q := range w.Quotes {
		if q.ID == key {
			return i, q
		}
	}
	return -1, domain.Quote{}
}
func (w Workspace) product(key string) (domain.Product, bool) {
	for _, p := range w.Products {
		if p.ID == key {
			return p, true
		}
	}
	return domain.Product{}, false
}
