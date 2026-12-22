package domain

// CustomerContact is an additional purchasing, billing or shared contact.
// The primary contact stays on Customer for compatibility with old workspaces.
type CustomerContact struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Phone string `json:"phone"`
	Email string `json:"email"`
	Role  string `json:"role"`
}
