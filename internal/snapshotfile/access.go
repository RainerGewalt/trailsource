package snapshotfile

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/RainerGewalt/trailsource/internal/inventory"
)

// currentWrite is the CurrentWrite bit of AccessLevel and UserAccessLevel
// (OPC 10000-3, AccessLevelType).
const currentWrite = 1 << 1

// writes reports whether a change of an access level had CurrentWrite before
// and has it after. Both are false for every other field.
func writes(c inventory.Change) (before, after bool) {
	if c.Field != FieldAccessLevel && c.Field != FieldUserAccessLevel {
		return false, false
	}
	o, errO := strconv.ParseUint(c.Old, 10, 8)
	n, errN := strconv.ParseUint(c.New, 10, 8)
	if errO != nil || errN != nil {
		return false, false
	}
	return o&currentWrite != 0, n&currentWrite != 0
}

func accessOf(it Item, field string) uint8 {
	if field == FieldAccessLevel {
		return it.AccessLevel
	}
	return it.UserAccessLevel
}

// readAccess reports whether the browse read this access level. A state file
// of run does not say: it holds 0 for an unread level, so 0 counts as unread.
func readAccess(f *File, it Item, field string) bool {
	if f.FromState {
		return accessOf(it, field) != 0
	}
	return !slices.Contains(it.AccessUnread, field)
}

// mayWrite reports whether a level had CurrentWrite as far as the file can
// tell: an unread level may have had it, except that a session is never
// allowed more than the server allows in general.
func mayWrite(f *File, it Item, field string) bool {
	if readAccess(f, it, field) {
		return accessOf(it, field)&currentWrite != 0
	}
	return field == FieldAccessLevel || mayWrite(f, it, FieldAccessLevel)
}

// Access is what two files leave open about lost write access.
type Access struct {
	// Problems says why it cannot be told; none means that the listed changes
	// decide it. All of them are Incomplete.
	Problems []Problem
	// Unattributed counts the listed write_lost changes that may come from
	// another user rather than from the server.
	Unattributed int
	// AssumesSameUser is set when no loss is seen, but only under the
	// assumption that both logins were the same user.
	AssumesSameUser bool
}

// anonymous is the one login that is the same user every time. Every other
// login has a name, and a snapshot never records it.
const anonymous = "anonymous"

// WriteAccess looks for what the comparison of the access levels cannot tell.
// AccessLevel is a statement about the server and always comparable.
// UserAccessLevel is one about the user: a loss is only known to be the
// server's when both sessions are known to be the same user. The caller asks
// only when a lost write access matters.
func WriteAccess(oldF, newF *File) Access {
	oldItems, _ := split(oldF.Items)
	newItems, _ := split(newF.Items)
	oldByKey := make(map[string]Item, len(oldItems))
	for _, it := range oldItems {
		oldByKey[it.Key()] = it
	}
	var unread, userOnly []string
	userWrote := false
	for _, it := range newItems {
		prev, both := oldByKey[it.Key()]
		if !both {
			continue
		}
		userWrote = userWrote || mayWrite(oldF, prev, FieldUserAccessLevel)
		for _, field := range []string{FieldAccessLevel, FieldUserAccessLevel} {
			newRead := readAccess(newF, it, field)
			if readAccess(oldF, prev, field) && newRead {
				continue
			}
			// Only where a loss is possible: the level may have allowed
			// writing before and is not known to allow it now.
			if mayWrite(oldF, prev, field) && (!newRead || accessOf(it, field)&currentWrite == 0) {
				unread = append(unread, it.BrowsePath)
				break
			}
		}
		if lostWrite(oldF, prev, newF, it, FieldUserAccessLevel) && !lostWrite(oldF, prev, newF, it, FieldAccessLevel) {
			userOnly = append(userOnly, it.BrowsePath)
		}
	}
	var out Access
	a, b := oldF.Session, newF.Session
	named := a != nil && b != nil
	switch {
	case named && a.Auth == anonymous && b.Auth == anonymous:
		// The same user: a loss is a loss.
	case named && a.Auth != b.Auth && userWrote:
		detail := fmt.Sprintf("the snapshots were taken with different logins (old %s, new %s), so it cannot be told whether a user lost write access; take both with the same login", a.Auth, b.Auth)
		if len(userOnly) > 0 {
			detail += "; only the session lost it on " + some(userOnly)
		}
		out.Problems = append(out.Problems, Problem{Code: ProblemUserContext, Incomplete: true, Detail: detail})
		out.Unattributed = len(userOnly)
	case len(userOnly) > 0:
		out.Problems = append(out.Problems, Problem{Code: ProblemUserContext, Incomplete: true, Detail: "only the session lost write access, and the files do not record which user it was, so another user may be the reason; if both were the same user, --allow-incomplete counts it as lost: " + some(userOnly)})
		out.Unattributed = len(userOnly)
	default:
		out.AssumesSameUser = userWrote
	}
	if len(unread) > 0 {
		out.Problems = append(out.Problems, Problem{Code: ProblemAccessUnread, Incomplete: true, Detail: "the access rights could not be read, so it cannot be told whether write access was lost: " + some(unread)})
	}
	return out
}

// lostWrite reports whether both files read this level and it no longer holds
// CurrentWrite.
func lostWrite(oldF *File, prev Item, newF *File, it Item, field string) bool {
	return readAccess(oldF, prev, field) && readAccess(newF, it, field) &&
		accessOf(prev, field)&currentWrite != 0 && accessOf(it, field)&currentWrite == 0
}

// some joins the first few names, so that a message stays readable.
func some(names []string) string {
	const most = 5
	if len(names) <= most {
		return strings.Join(names, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(names[:most], ", "), len(names)-most)
}
