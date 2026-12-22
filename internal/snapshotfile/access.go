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

// AccessProblems returns why it cannot be told whether write access was lost;
// none means that a comparison of the access levels decides it. The caller
// asks only when a lost write access matters. All of them are Incomplete.
func AccessProblems(oldF, newF *File) []Problem {
	oldItems, _ := split(oldF.Items)
	newItems, _ := split(newF.Items)
	oldByKey := make(map[string]Item, len(oldItems))
	for _, it := range oldItems {
		oldByKey[it.Key()] = it
	}
	var unread, unsure []string
	userWrote := false
	for _, it := range newItems {
		prev, both := oldByKey[it.Key()]
		if !both {
			continue
		}
		userWrote = userWrote || mayWrite(oldF, prev, FieldUserAccessLevel)
		for _, field := range []string{FieldAccessLevel, FieldUserAccessLevel} {
			oldRead, newRead := readAccess(oldF, prev, field), readAccess(newF, it, field)
			if oldRead && newRead {
				continue
			}
			// Only where a loss is possible: the level may have allowed
			// writing before and is not known to allow it now.
			if mayWrite(oldF, prev, field) && (!newRead || accessOf(it, field)&currentWrite == 0) {
				unread = append(unread, it.BrowsePath)
				break
			}
		}
		if userLostWrite(oldF, prev, newF, it) {
			unsure = append(unsure, it.BrowsePath)
		}
	}
	var out []Problem
	a, b := oldF.Session, newF.Session
	switch {
	case a != nil && b != nil && a.Auth != b.Auth && userWrote:
		out = append(out, Problem{Code: ProblemUserContext, Incomplete: true, Detail: fmt.Sprintf("the snapshots were taken with different logins (old %s, new %s), so it cannot be told whether a user lost write access; take both with the same login", a.Auth, b.Auth)})
	case (a == nil || b == nil) && len(unsure) > 0:
		out = append(out, Problem{Code: ProblemUserContext, Incomplete: true, Detail: "only the session lost write access, and at least one file does not say which kind of login it used, so the login may be the reason: " + some(unsure)})
	}
	if len(unread) > 0 {
		out = append(out, Problem{Code: ProblemAccessUnread, Incomplete: true, Detail: "the access rights could not be read, so it cannot be told whether write access was lost: " + some(unread)})
	}
	return out
}

// userLostWrite reports whether the session lost CurrentWrite on a variable
// that the server still lets others write.
func userLostWrite(oldF *File, prev Item, newF *File, it Item) bool {
	return readAccess(oldF, prev, FieldUserAccessLevel) && readAccess(newF, it, FieldUserAccessLevel) &&
		prev.UserAccessLevel&currentWrite != 0 && it.UserAccessLevel&currentWrite == 0 &&
		mayWrite(newF, it, FieldAccessLevel)
}

// UserOnlyWriteLost counts the variables that the server still lets others
// write and the session no longer.
func UserOnlyWriteLost(oldF, newF *File) int {
	oldByKey := make(map[string]Item, len(oldF.Items))
	for _, it := range oldF.Items {
		oldByKey[it.Key()] = it
	}
	n := 0
	for _, it := range newF.Items {
		if prev, both := oldByKey[it.Key()]; both && !isServerDiagnostics(it) && userLostWrite(oldF, prev, newF, it) {
			n++
		}
	}
	return n
}

// some joins the first few names, so that a message stays readable.
func some(names []string) string {
	const most = 5
	if len(names) <= most {
		return strings.Join(names, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(names[:most], ", "), len(names)-most)
}
