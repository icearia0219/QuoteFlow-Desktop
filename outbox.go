package main

import (
	"log"

	"github.com/gin-gonic/gin"
	"quoteflow/internal/observe"
)

// A staged record shares the workspace's atomic file replacement / SQL update.
// Acknowledgements are only a cache. Dropping the cache causes re-checks by
// trace ID, never a replay of the business request or of a provider call.
func (s *Store) stageTrace(c *gin.Context, w *Workspace) {
	v, ok := c.Get("auditRun")
	if !ok {
		return
	}
	actor := scope(c).actor
	j := c.MustGet("journal").(*journal)
	s.stageRun(w, j, actor, *record(c), v.(*observe.Run))
}
func (s *Store) stageRun(w *Workspace, j *journal, actor Member, staged RunRecord, run *observe.Run) {
	w.pending = s.undelivered(j, actor.TeamID, w.pending)
	clear(s.delivered)
	staged.Trace = run.Snapshot()
	staged.ActorID, staged.ActorRole = actor.ID, actor.Role
	staged.Committed = true
	w.pending = append(w.pending, staged)
	if s.sending == nil {
		s.sending = make(map[string]bool)
	}
	s.sending[staged.ID] = true
}

func (s *Store) acknowledge(id string, stored bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.sending, id)
	if stored {
		s.markDelivered(id)
	}
}
func (s *Store) markDelivered(id string) {
	if s.delivered == nil {
		s.delivered = make(map[string]bool)
	}
	s.delivered[id] = true
}

// Caller holds s.mu. Never race a request that is about to append its final
// (more complete) trace. Bound work and stop after the first storage error.
func (s *Store) undelivered(j *journal, team string, queue []RunRecord) []RunRecord {
	left := queue[:0]
	budget := 8
	for _, r := range queue {
		if s.delivered[r.ID] {
			continue
		}
		if !s.sending[r.ID] && budget > 0 {
			budget--
			if err := j.recover(team, r); err == nil {
				s.markDelivered(r.ID)
				continue
			}
			budget = 0
			log.Printf("trace_id=%s reconcile=deferred", r.ID)
		}
		left = append(left, r)
	}
	return left
}

// A trace read can repair an interrupted write even before the next edit.
// No rewrite of the business file, no revision bump and no new business log.
func (j *journal) reconcile(c *gin.Context) {
	who := scope(c)
	s := who.store
	remaining, err := s.reconcileTraces(j, who.actor.TeamID)
	if err != nil {
		c.AbortWithStatusJSON(503, gin.H{"error": "无法读取工作区以核对运行记录，请检查存储。"})
		return
	}
	c.Set("pendingTraces", remaining)
	c.Next()
}

func (s *Store) reconcileTraces(j *journal, team string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	w, err := s.read()
	if err != nil {
		return 0, err
	}
	return len(s.undelivered(j, team, w.pending)), nil
}
