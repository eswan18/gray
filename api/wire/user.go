package wire

import "github.com/google/uuid"

// User is the signed-in user's own settings: GET /me.
type User struct {
	ID uuid.UUID `json:"id"`
	// Username is the identity service's username for the signed-in
	// account, as sign-in last stored it, and "" when it is unknown. It is
	// identity's, not a setting: UserPatch has no such member.
	Username    string  `json:"username"`
	DisplayName *string `json:"display_name"`
	// Timezone is an IANA name, such as Europe/Paris or UTC.
	Timezone          string    `json:"timezone"`
	PersonalProjectID uuid.UUID `json:"personal_project_id"`
	// NewTaskRepeatMode and NewTaskOverdueMode are the modes a new task
	// gets when its request gives none.
	NewTaskRepeatMode  string `json:"new_task_repeat_mode"`
	NewTaskOverdueMode string `json:"new_task_overdue_mode"`
	// Today is the current date in Timezone, by the database's clock.
	Today Date `json:"today"`
	// Owner is whether the account is one of the server's owners
	// (OWNER_USER_IDS), who decide in the web app who else may use Gray.
	Owner bool `json:"owner"`
}

// UserPatch is PATCH /me: the four settings a user may change, each absent
// (unchanged), null or a value. Only DisplayName may be null, which clears
// it; null for any other is refused.
type UserPatch struct {
	DisplayName        Optional[string] `json:"display_name,omitzero"`
	Timezone           Optional[string] `json:"timezone,omitzero"`
	NewTaskRepeatMode  Optional[string] `json:"new_task_repeat_mode,omitzero"`
	NewTaskOverdueMode Optional[string] `json:"new_task_overdue_mode,omitzero"`
}
