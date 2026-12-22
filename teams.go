package main

import (
	"database/sql"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"sync"

	"github.com/gin-gonic/gin"
)

var denied = errors.New("仅限未参与本版制单或提交的管理员、审核员操作")

// The login session selects the store; team IDs in request payloads are ignored.
// Always share a single file lock for all members of the same workspace.
type workspaces struct {
	jobs  chan assistTarget
	mu    sync.Mutex
	base  *Store
	teams map[string]*Store
}

func (r *workspaces) forMember(m Member) (*Store, error) {
	if m.TeamID == "demo" && m.Role == "demo" || m.TeamID == "legacy" && m.Role != "demo" {
		return r.base, nil
	}
	key := m.TeamID
	if key == "" || key == "demo" || key == "legacy" || !filepath.IsLocal(key) || strings.ContainsAny(key, "\\/:.") {
		return nil, errors.New("工作区无效")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if s := r.teams[key]; s != nil {
		return s, nil
	}
	var s *Store
	var err error
	if r.base.db == nil {
		s, err = openStore(filepath.Join(r.base.path+".teams", key+".json"), "", false)
		if err == nil && m.Personal {
			// Local suggestions only. Explicit opt-out survives later openings.
			var w Workspace
			w, err = s.read()
			if err == nil && !w.assistEnabled && !w.assistDisabled {
				w.assistEnabled = true
				err = s.persist(&w)
			}
		}
	} else {
		s = &Store{db: r.base.db, team: key}
		_, err = s.db.Exec("CREATE TABLE IF NOT EXISTS quoteflow_team_workspace (id TEXT PRIMARY KEY, revision INTEGER NOT NULL, payload JSONB NOT NULL)")
		if err == nil {
			_, err = s.read()
			if errors.Is(err, sql.ErrNoRows) {
				w := seed(false)
				w.assistEnabled = m.Personal
				err = s.persist(&w)
				if errors.Is(err, stale) {
					_, err = s.read()
				}
			}
		}
	}
	if err != nil {
		return nil, err
	}
	r.teams[key] = s
	return s, nil
}

type requestScope struct {
	actor Member
	store *Store
	model *connection
}

func scope(c *gin.Context) requestScope { return c.MustGet("requestScope").(requestScope) }

func (r *workspaces) authorize(auth *authService) gin.HandlerFunc {
	return func(c *gin.Context) {
		session, err := auth.authenticated(c)
		if err != nil {
			authError(c, http.StatusServiceUnavailable, "账户存储无法读取，请检查本机数据。")
			return
		}
		if session == nil {
			authError(c, http.StatusUnauthorized, "请重新登录或刷新页面。")
			return
		}
		m := session.user
		expected := c.GetHeader("X-QuoteFlow-User")
		// A stale tab must not write to another account after a login change.
		if m.ID == "" || ((expected != "" || c.Request.Method != http.MethodGet) && expected != m.ID) {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "请重新登录或刷新页面。"})
			return
		}
		s, err := r.forMember(m)
		if err != nil {
			c.AbortWithStatusJSON(500, gin.H{"error": "工作区暂时无法读取。"})
			return
		}
		c.Set("requestScope", requestScope{m, s, session.model})
		c.Next()
	}
}

func (s *Store) persistTeam(w *Workspace, data []byte) error {
	r, err := s.db.Exec("INSERT INTO quoteflow_team_workspace(id,revision,payload) VALUES($1,$2,$3) ON CONFLICT (id) DO UPDATE SET revision=EXCLUDED.revision,payload=EXCLUDED.payload WHERE quoteflow_team_workspace.revision=$4", s.team, w.Revision, string(data), w.Revision-1)
	if err != nil {
		return err
	}
	n, err := r.RowsAffected()
	if err == nil && n != 1 {
		return stale
	}
	return err
}
