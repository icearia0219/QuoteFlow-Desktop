package main

import (
	"context"

	"quoteflow/internal/wecom"
	"strings"
	"time"
)

func wechatSource() channelSource {
	c := wecom.Config{CorpID: channelEnv("WECOM_CORP_ID"), Secret: channelEnv("WECOM_SECRET"), OpenKFID: channelEnv("WECOM_OPEN_KFID")}
	d := channelSource{Kind: "wecom", Name: "微信客服", Account: c.OpenKFID, Key: tokenHash("wecom|" + c.CorpID + "|" + c.OpenKFID), Unknown: wecom.ErrSendUnknown}
	if err := c.Validate(); err != nil {
		d.Reason = err.Error()
	}
	d.Fetch = func(ctx context.Context, cursor string) ([]channelItem, string, int, error) {
		batch, next, err := c.Fetch(ctx, cursor, 50)
		if err != nil {
			return nil, cursor, 0, err
		}
		var items []channelItem
		for _, v := range batch {
			text := strings.ReplaceAll(v.Text, "\r\n", "\n")
			if !validMailString(text, 30000, true) || !validMailString(v.Sender, 128, false) {
				continue
			}
			items = append(items, channelItem{External: "wx:" + tokenHash(d.Key+"|"+v.ID), Sender: v.Sender, SentAt: time.Unix(v.SentAt, 0).In(zone).Format(time.RFC3339), Text: text})
		}
		return items, next, len(batch) - len(items), nil
	}
	d.Send = func(ctx context.Context, to, subject, body, id string) error { return c.Send(ctx, to, body, id) }
	return d
}
