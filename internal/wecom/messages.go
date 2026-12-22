package wecom

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

type Item struct {
	ID, Sender, Text string
	SentAt           int64
}

type content struct {
	Content string `json:"content"`
}

type message struct {
	ID      string  `json:"msgid"`
	Account string  `json:"open_kfid"`
	Sender  string  `json:"external_userid"`
	Time    int64   `json:"send_time"`
	Origin  int     `json:"origin"`
	Type    string  `json:"msgtype"`
	Text    content `json:"text"`
}

// Fetch returns a bounded batch. The caller commits deduplicated Item.IDs and
// next together, partitioned by workspace, enterprise and OpenKFID. A page
// without text can still advance next. Errors never advance the cursor.
func (c Config) Fetch(ctx context.Context, cursor string, limit int) (items []Item, next string, err error) {
	return platform.fetch(ctx, c, cursor, limit)
}

func (p *client) fetch(ctx context.Context, c Config, cursor string, limit int) ([]Item, string, error) {
	if err := c.Validate(); err != nil {
		return nil, cursor, err
	}
	if limit < 1 || limit > 1000 || (cursor != "" && !opaque(cursor, 64)) {
		return nil, cursor, errors.New("请核对微信客服同步游标和每次读取条数（1 到 1000）")
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	next := cursor
	visited := map[string]bool{cursor: true}
	seen := map[string]bool{}
	var items []Item
	// Polling without a callback token is rate-limited. Never loop endlessly
	// through empty event pages. The next manual sync resumes from next.
	const maxPages = 4
	for range maxPages {
		room := limit - len(items)
		q := map[string]any{"open_kfid": c.OpenKFID, "limit": room}
		if next != "" {
			q["cursor"] = next
		}
		r, err := p.call(ctx, c, "/kf/sync_msg", q)
		if err != nil {
			return nil, cursor, err
		}
		if r.More == nil || *r.More < 0 || *r.More > 1 || len(r.Messages) > room {
			return nil, cursor, errProtocol
		}
		if len(r.Messages) == 0 && *r.More == 0 && (r.Next == "" || r.Next == next) {
			break
		}
		if !opaque(r.Next, 64) || visited[r.Next] {
			return nil, cursor, errProtocol
		}
		next = r.Next
		visited[next] = true
		for _, m := range r.Messages {
			if m.Account != c.OpenKFID || m.Origin != 3 || m.Type != "text" || seen[m.ID] {
				continue
			}
			if !opaque(m.ID, 256) || !opaque(m.Sender, 128) || m.Time <= 0 || m.Time > 253402300799 || strings.TrimSpace(m.Text.Content) == "" || strings.ContainsRune(m.Text.Content, 0) {
				return nil, cursor, errProtocol
			}
			seen[m.ID] = true
			items = append(items, Item{ID: m.ID, Sender: m.Sender, Text: m.Text.Content, SentAt: m.Time})
		}
		if *r.More == 0 || len(items) == limit {
			break
		}
	}
	return items, next, nil
}

var platformID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)

// Send requires a stable, unique per-send ID supplied before attempting
// transport. A nil result indicates platform acceptance only.
func (c Config) Send(ctx context.Context, to, body, id string) error {
	return platform.send(ctx, c, to, body, id)
}

func (p *client) send(ctx context.Context, c Config, to, body, id string) error {
	if err := c.Validate(); err != nil {
		return err
	}
	if !opaque(to, 128) || strings.TrimSpace(id) == "" {
		return errors.New("请核对微信客户标识和本次发送编号")
	}
	if !utf8.ValidString(body) || strings.TrimSpace(body) == "" || len(body) > 2048 || strings.ContainsRune(body, 0) {
		return errors.New("微信客服文本不能为空，最多 2048 个 UTF-8 字节，请缩短后确认")
	}
	if !platformID.MatchString(id) {
		digest := sha256.Sum256([]byte(id))
		id = hex.EncodeToString(digest[:16])
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	r, err := p.call(ctx, c, "/kf/send_msg", map[string]any{
		"open_kfid": c.OpenKFID, "touser": to, "msgid": id, "msgtype": "text", "text": content{Content: body},
	})
	if err != nil {
		return err
	}
	if r.MessageID != id {
		return ErrSendUnknown
	}
	return nil
}
