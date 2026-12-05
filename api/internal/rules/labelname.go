package rules

// DateShortcutNameMessage is the server's refusal, on the field name, of a
// label name IsDateShortcutName accepts. gray refuses such a name before it
// sends it, in the same words (internal/cli, TestLabelNameRuleIsTheServers).
const DateShortcutNameMessage = "a label cannot be named like a date shortcut, such as 3d or 2w " +
	"(digits and then d, w, m or y)"

// IsDateShortcutName reports whether name, as it is to be stored (trimmed),
// is shaped like the body of a relative date shortcut, the 3d of +3d: one
// or more ASCII digits, of any number, and then exactly one of d, w, m or
// y, in either case, and nothing else. A label may not be named so
// (migration 0012, labels_name_not_a_date_shortcut, whose regular
// expression is ^[0123456789]+[dDwWmMyY]$), so that in typed task entry a
// plus, digits and a unit is always a date and anything else after a plus
// is a label.
//
// It reads bytes: every byte of a multi-byte UTF-8 character is 0x80 or
// more, so no other character, a digit of another script among them, is
// taken for an ASCII digit or letter.
func IsDateShortcutName(name string) bool {
	n := len(name)
	if n < 2 {
		return false
	}
	switch name[n-1] {
	case 'd', 'D', 'w', 'W', 'm', 'M', 'y', 'Y':
	default:
		return false
	}
	for i := range n - 1 {
		if name[i] < '0' || name[i] > '9' {
			return false
		}
	}
	return true
}
