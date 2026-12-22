package mailbox

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

// Item.ID is stable for this account, INBOX, UIDVALIDITY and UID.
// Raw is nil when a message is empty or larger than the 2 MiB intake limit.
type Item struct {
	ID  string
	Raw []byte
}

const maxRaw = 2 << 20

// Fetch returns one ascending page. Commit next only with the whole page.
// On any protocol failure the caller keeps its original cursor.
func (c Config) Fetch(ctx context.Context, cursor string, limit int) ([]Item, string, error) {
	return (transport{Config: c}).fetch(ctx, cursor, limit)
}

func (t transport) fetch(ctx context.Context, cursor string, limit int) ([]Item, string, error) {
	if err := t.Validate(); err != nil {
		return nil, cursor, err
	}
	if limit < 1 || limit > 50 {
		return nil, cursor, errors.New("单次收件数量应为 1 至 50 封")
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	conn, closeConn, err := t.connect(ctx, t.IMAP)
	if err != nil {
		return nil, cursor, err
	}
	defer closeConn()
	cl := imapclient.New(conn, nil)
	defer cl.Close()
	if err := t.loginIMAP(ctx, cl); err != nil {
		return nil, cursor, err
	}
	box, err := examineInbox(ctx, cl)
	if err != nil {
		return nil, cursor, err
	}
	account := sha256.Sum256([]byte(t.IMAP + "\x00" + t.Address + "\x00" + t.login()))
	prefix := fmt.Sprintf("%x:%d:", account[:12], box.UIDValidity)
	ids, err := pageUIDs(cl, box, prefix, cursor, limit)
	if err != nil {
		return nil, cursor, safeError(ctx, "无法读取收件箱索引，已保留原同步位置")
	}
	if len(ids) == 0 {
		return nil, prefix + strconv.FormatUint(uint64(box.UIDNext-1), 10), nil
	}
	items, err := fetchItems(cl, ids, prefix)
	if err != nil {
		return nil, cursor, safeError(ctx, "收件箱内容发生变化或传输中断，已保留原同步位置，请重试")
	}
	return items, items[len(items)-1].ID, nil
}

func (t transport) loginIMAP(ctx context.Context, cl *imapclient.Client) error {
	if cl.WaitGreeting() != nil || cl.Login(t.login(), t.Password).Wait() != nil {
		return safeError(ctx, "IMAP 登录失败，请检查服务是否启用、账号和授权码")
	}
	return nil
}

func examineInbox(ctx context.Context, cl *imapclient.Client) (*imap.SelectData, error) {
	if cl.Caps().Has(imap.CapID) {
		// Some providers require client identification before EXAMINE.
		_, _ = cl.ID(&imap.IDData{Name: "QuoteFlow"}).Wait()
	}
	box, err := cl.Select("INBOX", &imap.SelectOptions{ReadOnly: true}).Wait()
	if err != nil || box.UIDValidity == 0 || box.UIDNext == 0 {
		return nil, safeError(ctx, "无法只读打开收件箱或读取 UID 信息，请检查 IMAP 支持")
	}
	return box, nil
}

var errIndex = errors.New("invalid IMAP index")

// Start at the most recent N sequence numbers, then page strictly by UID.
// A closed upper bound avoids IMAP's surprising UID n:* match for n > maxUID.
func pageUIDs(cl *imapclient.Client, box *imap.SelectData, prefix, cursor string, limit int) ([]imap.UID, error) {
	var criteria imap.SearchCriteria
	var last imap.UID
	if raw, ok := strings.CutPrefix(cursor, prefix); ok {
		num, err := strconv.ParseUint(raw, 10, 32)
		if err != nil || imap.UID(num) >= box.UIDNext {
			return nil, errIndex
		}
		last = imap.UID(num)
		if last+1 == box.UIDNext {
			return nil, nil
		}
		criteria.UID = []imap.UIDSet{{{Start: last + 1, Stop: box.UIDNext - 1}}}
	} else if box.NumMessages > 0 {
		first := box.NumMessages - min(box.NumMessages, uint32(limit)) + 1
		criteria.SeqNum = []imap.SeqSet{{{Start: first, Stop: box.NumMessages}}}
	}
	if box.NumMessages == 0 {
		return nil, nil
	}
	res, err := cl.UIDSearch(&criteria, nil).Wait()
	if err != nil {
		return nil, errIndex
	}
	set, ok := res.All.(imap.UIDSet)
	if !ok || set.Dynamic() {
		return nil, errIndex
	}
	if len(criteria.SeqNum) > 0 && len(set) == 0 {
		// A nonempty initial window disappeared between EXAMINE and SEARCH.
		return nil, errIndex
	}
	// Do not expand an entire ESEARCH range to produce a single page.
	ids := make([]imap.UID, 0, limit)
	for _, r := range set {
		if r.Start <= last || r.Stop >= box.UIDNext || r.Start > r.Stop {
			return nil, errIndex
		}
		for uid := r.Start; uid <= r.Stop; uid++ {
			ids = append(ids, uid)
			if len(ids) == limit {
				return ids, nil
			}
		}
		last = r.Stop
	}
	return ids, nil
}

// Require an explicit RFC822.SIZE. An unsolicited flag update must never
// masquerade as an empty message and advance the cursor.
func messageSizes(cl *imapclient.Client, ids []imap.UID) (map[imap.UID]int64, error) {
	cmd := cl.Fetch(imap.UIDSetNum(ids...), &imap.FetchOptions{RFC822Size: true})
	defer cmd.Close()
	sizes := make(map[imap.UID]int64, len(ids))
	for msg := cmd.Next(); msg != nil; msg = cmd.Next() {
		var uid imap.UID
		size := int64(-1)
		for item := msg.Next(); item != nil; item = msg.Next() {
			switch x := item.(type) {
			case imapclient.FetchItemDataUID:
				uid = x.UID
			case imapclient.FetchItemDataRFC822Size:
				size = x.Size
			}
		}
		if uid == 0 || size < 0 {
			return nil, errIndex
		}
		sizes[uid] = size
	}
	if cmd.Close() != nil || len(sizes) != len(ids) {
		return nil, errIndex
	}
	return sizes, nil
}

func fetchItems(cl *imapclient.Client, ids []imap.UID, prefix string) ([]Item, error) {
	sizes, err := messageSizes(cl, ids)
	if err != nil {
		return nil, err
	}
	items := make([]Item, len(ids))
	index := make(map[imap.UID]int)
	var wanted imap.UIDSet
	for i, uid := range ids {
		size, ok := sizes[uid]
		if !ok {
			return nil, errIndex
		}
		items[i].ID = prefix + strconv.FormatUint(uint64(uid), 10)
		if size > 0 && size <= maxRaw {
			index[uid] = i
			wanted.AddNum(uid)
		}
	}
	if len(index) == 0 {
		return items, nil
	}
	body := &imap.FetchItemBodySection{Peek: true}
	cmd := cl.Fetch(wanted, &imap.FetchOptions{BodySection: []*imap.FetchItemBodySection{body}})
	defer cmd.Close()
	for msg := cmd.Next(); msg != nil; msg = cmd.Next() {
		var uid imap.UID
		var raw []byte
		for part := msg.Next(); part != nil; part = msg.Next() {
			switch x := part.(type) {
			case imapclient.FetchItemDataUID:
				uid = x.UID
			case imapclient.FetchItemDataBodySection:
				if !x.MatchCommand(body) || x.Literal == nil || x.Literal.Size() <= 0 || x.Literal.Size() > maxRaw || raw != nil {
					return nil, errIndex
				}
				raw = make([]byte, x.Literal.Size())
				if _, err := io.ReadFull(x.Literal, raw); err != nil {
					return nil, errIndex
				}
			}
		}
		i, ok := index[uid]
		if !ok || int64(len(raw)) != sizes[uid] {
			return nil, errIndex
		}
		items[i].Raw = raw
		delete(index, uid)
	}
	if cmd.Close() != nil || len(index) != 0 {
		return nil, errIndex
	}
	return items, nil
}
