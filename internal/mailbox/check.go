package mailbox

import (
	"context"
	"crypto/rand"
	"errors"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

var (
	ErrCheckTLS    = errors.New("邮箱 TLS 连接失败")
	ErrNotReceived = errors.New("SMTP 已受理，暂未在收件箱查到唯一标记")
	ErrCheckInbox  = errors.New("SMTP 已受理，但未能核对收件箱")
)

// CheckProtocol stops after the handshake or login. It does not open INBOX,
// enumerate messages or submit an SMTP envelope.
func (c Config) CheckProtocol(ctx context.Context, protocol string, tlsOnly bool) error {
	return (transport{Config: c}).checkProtocol(ctx, protocol, tlsOnly)
}

func (t transport) checkProtocol(ctx context.Context, protocol string, tlsOnly bool) error {
	addr := t.IMAP
	if protocol == "SMTP" {
		addr = t.SMTP
	} else if protocol != "IMAP" {
		return errors.New("未知邮箱协议")
	}
	if !endpoint(addr) {
		return ErrCheckTLS
	}
	if !tlsOnly {
		if err := t.Validate(); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	conn, closeConn, err := t.connect(ctx, addr)
	if err != nil {
		return ErrCheckTLS
	}
	defer closeConn()
	if tlsOnly {
		return nil
	}
	if protocol == "IMAP" {
		cl := imapclient.New(conn, nil)
		defer cl.Close()
		return t.loginIMAP(ctx, cl)
	}
	_, err = t.loginSMTP(ctx, conn)
	return err
}

// CheckSelfDelivery submits precisely one fixed message to the authenticated
// address. The caller must obtain explicit confirmation for each invocation.
func (c Config) CheckSelfDelivery(ctx context.Context) error {
	return (transport{Config: c}).checkSelfDelivery(ctx, rand.Text(), 5*time.Second)
}

func (t transport) checkSelfDelivery(ctx context.Context, marker string, interval time.Duration) error {
	if t.login() != t.Address {
		return errors.New("仅支持向登录邮箱本身发送测试信")
	}
	subject := "QuoteFlow " + marker
	if err := t.send(ctx, t.Address, subject, "QuoteFlow mailbox test. No reply needed.", marker); err != nil {
		return err
	}
	// The server accepted DATA. Never submit again, including on lookup failure.
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	conn, closeConn, err := t.connect(ctx, t.IMAP)
	if err != nil {
		return ErrCheckInbox
	}
	defer closeConn()
	cl := imapclient.New(conn, nil)
	defer cl.Close()
	if t.loginIMAP(ctx, cl) != nil {
		return ErrCheckInbox
	}
	if _, err := examineInbox(ctx, cl); err != nil {
		return ErrCheckInbox
	}
	// A random ID, not a lookup of recent messages. No FETCH or body download.
	id := MessageID(t.Address, marker)
	for attempt := 0; attempt < 7; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return ErrCheckInbox
			case <-time.After(interval):
			}
			if cl.Noop().Wait() != nil {
				return ErrCheckInbox
			}
		}
		if err := uniqueHeader(cl, "Message-ID", id); err != ErrNotReceived {
			return err
		}
	}
	// A provider may not preserve or index Message-ID. Only use the full
	// one-time subject after empty results, never to override ambiguity.
	return uniqueHeader(cl, "Subject", subject)
}

func uniqueHeader(cl *imapclient.Client, key, value string) error {
	query := &imap.SearchCriteria{Header: []imap.SearchCriteriaHeaderField{{Key: key, Value: value}}}
	result, err := cl.UIDSearch(query, nil).Wait()
	if err != nil {
		return ErrCheckInbox
	}
	ids, ok := result.All.(imap.UIDSet)
	if !ok || ids.Dynamic() || len(ids) > 1 {
		return ErrCheckInbox
	}
	if len(ids) == 0 {
		return ErrNotReceived
	}
	if ids[0].Start == 0 || ids[0].Start != ids[0].Stop {
		return ErrCheckInbox
	}
	return nil
}
