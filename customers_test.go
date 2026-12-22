package main

import (
	"strings"
	"testing"

	"quoteflow/internal/domain"
)

func TestCustomerContactsPreserveOlderClientUpdates(t *testing.T) {
	a := localAPI(t)
	input := map[string]any{
		"name":     "木禾生活",
		"contact":  "林晓",
		"email":    " lin@example.com ",
		"contacts": []map[string]string{{"name": "财务", "email": "finance@example.com", "role": "开票"}, {"phone": "021-12345", "role": "采购"}},
	}
	a.call("customers", input, 200)
	after := a.state()
	customer := after.Customers[0]
	if customer.Email != "lin@example.com" || len(customer.Contacts) != 2 || customer.Contacts[0].ID == "" || customer.Contacts[0].ID == customer.Contacts[1].ID {
		t.Fatal(customer)
	}
	a.call("customers", map[string]string{"id": customer.ID, "name": customer.Name, "contact": customer.Contact, "note": "改备注"}, 200, after.Revision)
	latest := a.state().Customers[0]
	if latest.Email != customer.Email || len(latest.Contacts) != 2 || latest.Contacts[0] != customer.Contacts[0] || latest.Note != "改备注" {
		t.Fatalf("legacy update lost contact data: %+v", latest)
	}
	a.call("customers", customer, 409, after.Revision)
	customer.Contacts[0].Email = "fixed@example.com"
	a.call("customers", customer, 200)
	if got := a.state().Customers[0].Contacts[0]; got != customer.Contacts[0] {
		t.Fatal(got)
	}
	bad := customer
	bad.ID = "c01"
	a.call("customers", bad, 409)
	bad = customer
	bad.Contacts = []domain.CustomerContact{customer.Contacts[0], customer.Contacts[0]}
	a.call("customers", bad, 409)
	a.call("customers", map[string]any{"id": customer.ID, "name": customer.Name, "email": "", "contacts": []string{}}, 200)
	cleared := a.state().Customers[0]
	if cleared.Email != "" || len(cleared.Contacts) != 0 {
		t.Fatal(cleared)
	}
}

func TestCustomerEmailValidation(t *testing.T) {
	a := localAPI(t)
	before := a.state()
	for _, invalid := range []string{"bad", "person@", "one@example.com,other@example.com", "hello@example.com\r\nBcc: x@example.com", "a..b@example.com", "a@examp\u202Ele.com", strings.Repeat("a", 65) + "@example.com"} {
		a.call("customers", map[string]any{"name": "测试", "email": invalid}, 400)
		a.call("customers", map[string]any{"name": "测试", "contacts": []map[string]string{{"email": invalid}}}, 400)
	}
	a.call("customers", map[string]any{"name": "测试", "contacts": []map[string]string{{"role": "仅有用途"}}}, 400)
	a.call("customers", map[string]any{"name": "测试", "contacts": make([]domain.CustomerContact, 31)}, 400)
	if a.state().Revision != before.Revision {
		t.Fatal("invalid contacts committed")
	}
	a.call("customers", map[string]string{"name": "仅邮箱", "email": "only@example.com"}, 200)
}
