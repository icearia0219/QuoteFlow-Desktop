package main

import (
	"errors"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"quoteflow/internal/domain"
)

// Older clients omit email and contacts. Only an explicit empty value clears them.
type customerCommand struct {
	ID       string                    `json:"id"`
	Name     string                    `json:"name"`
	Contact  string                    `json:"contact"`
	Phone    string                    `json:"phone"`
	Note     string                    `json:"note"`
	Email    *string                   `json:"email"`
	Contacts *[]domain.CustomerContact `json:"contacts"`
}

func mountCustomers(api *gin.RouterGroup) {
	api.POST("/customers", func(c *gin.Context) {
		var in customerCommand
		if !commandJSON(c, &in) {
			return
		}
		err := writeWorkspace(c, scope(c).store, func(w *Workspace) error {
			if revision := c.GetHeader("X-Workspace-Revision"); revision != "" && revision != strconv.Itoa(w.Revision) {
				return stale
			}
			var err error
			record(c).CustomerID, err = w.saveCustomer(in)
			if err == nil {
				w.chats.Revision++
			}
			return err
		})
		if err != nil {
			fail(c, err)
			return
		}
		scope(c).store.wakeChat()
		c.JSON(200, gin.H{"ok": true})
	})
}

func (w *Workspace) saveCustomer(in customerCommand) (string, error) {
	trim := strings.TrimSpace
	next := domain.Customer{
		Name: trim(in.Name), Contact: trim(in.Contact), Phone: trim(in.Phone),
		Note: trim(strings.ReplaceAll(in.Note, "\r\n", "\n")),
	}
	if next.Name == "" || !validMailString(next.Name, 100, false) {
		return "", errors.New("请填写客户名称，限 100 个字符")
	}
	if !validMailString(next.Contact, 60, false) || !validMailString(next.Phone, 40, false) || !validMailString(next.Note, 1000, true) {
		return "", errors.New("请检查联系人、电话或备注的格式和长度")
	}
	var old *domain.Customer
	if in.ID != "" {
		for i := range w.Customers {
			if w.Customers[i].ID == in.ID {
				old = &w.Customers[i]
				break
			}
		}
		if old == nil {
			return "", stale
		}
		next.ID, next.Email, next.Contacts = old.ID, old.Email, old.Contacts
	}
	if in.Email != nil {
		next.Email = trim(*in.Email)
		if next.Email != "" && !validMailbox(next.Email) {
			return "", errors.New("请填写一个有效的客户邮箱地址")
		}
	}
	if in.Contacts != nil {
		if len(*in.Contacts) > 30 {
			return "", errors.New("每位客户最多添加 30 位其他联系人")
		}
		existing := make(map[string]bool)
		for _, entry := range next.Contacts {
			existing[entry.ID] = true
		}
		next.Contacts = nil
		for _, entry := range *in.Contacts {
			entry.Name, entry.Phone = trim(entry.Name), trim(entry.Phone)
			entry.Role, entry.Email = trim(entry.Role), trim(entry.Email)
			if entry.Name == "" && entry.Phone == "" && entry.Email == "" {
				return "", errors.New("其他联系人至少填写姓名、电话或邮箱之一")
			}
			if !validMailString(entry.Name, 60, false) || !validMailString(entry.Role, 40, false) ||
				!validMailString(entry.Phone, 40, false) || (entry.Email != "" && !validMailbox(entry.Email)) {
				return "", errors.New("请检查其他联系人的姓名、用途、电话和邮箱格式")
			}
			switch {
			case entry.ID == "":
				entry.ID = id("contact-")
			case !existing[entry.ID]:
				return "", stale
			default:
				delete(existing, entry.ID) // Existing IDs are valid once and only in this customer's record.
			}
			next.Contacts = append(next.Contacts, entry)
		}
	}
	if old == nil {
		next.ID = id("c")
		w.Customers = append([]domain.Customer{next}, w.Customers...)
	} else {
		w.invalidateContactPreferences(*old, next)
		*old = next
	}
	return next.ID, nil
}
