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

// Undecided is what two files leave open about the kinds of change that were
// asked for.
type Undecided struct {
	// Problems says why it cannot be told; none means that the listed changes
	// decide it. All of them are Incomplete.
	Problems []Problem
	// Kinds names the kinds of change that the problems leave open, sorted.
	Kinds []string
	// Unattributed counts, by kind, the listed changes that may come from
	// another user rather than from the server.
	Unattributed map[string]int
	// AssumesSameUser is set when no change of a user's rights is seen, but
	// only under the assumption that both logins were the same user.
	AssumesSameUser bool
}

// anonymous is the one login that is the same user every time. Every other
// login has a name, and a snapshot never records it.
const anonymous = "anonymous"

// LeftOpen looks for what a comparison of the two files cannot tell about the
// given kinds of change.
//
// AccessLevel is a statement about the server and always comparable.
// UserAccessLevel is one about the user: a change is only known to be the
// server's when both sessions are known to be the same user. What a browse
// could not read is no statement at all.
func LeftOpen(oldF, newF *File, kinds []string) Undecided {
	asked := map[string]bool{}
	for _, k := range kinds {
		asked[k] = true
	}
	oldItems, _ := split(oldF.Items)
	newItems, _ := split(newF.Items)
	oldByKey := make(map[string]Item, len(oldItems))
	for _, it := range oldItems {
		oldByKey[it.Key()] = it
	}
	out := Undecided{Unattributed: map[string]int{}}
	open := map[string]bool{}
	var unread, userOnly, noShape []string
	common, userWrote := false, false
	for _, it := range newItems {
		prev, both := oldByKey[it.Key()]
		if !both {
			continue
		}
		common = true
		userWrote = userWrote || mayWrite(oldF, prev, FieldUserAccessLevel)
		listed := false
		for _, field := range []string{FieldAccessLevel, FieldUserAccessLevel} {
			newRead := readAccess(newF, it, field)
			if readAccess(oldF, prev, field) && newRead {
				continue
			}
			// A loss is possible only if the level may have allowed writing
			// before and is not known to allow it now.
			loss := asked[KindWriteLost] && mayWrite(oldF, prev, field) && (!newRead || accessOf(it, field)&currentWrite == 0)
			open[KindWriteLost] = open[KindWriteLost] || loss
			open[KindAccess] = open[KindAccess] || asked[KindAccess]
			if (loss || asked[KindAccess]) && !listed {
				unread, listed = append(unread, it.BrowsePath), true
			}
		}
		if kind := userChange(oldF, prev, newF, it); asked[kind] {
			userOnly = append(userOnly, it.BrowsePath)
			out.Unattributed[kind]++
		}
		if asked[KindShape] && !oldF.FromState && !newF.FromState && shapeUnknown(prev, it) {
			noShape = append(noShape, it.BrowsePath)
			open[KindShape] = true
		}
	}

	a, b := oldF.Session, newF.Session
	named := a != nil && b != nil
	what, only := "a user lost write access", "only the session lost write access"
	if asked[KindAccess] {
		what, only = "the rights of a user changed", "only the rights of the session changed"
	}
	lossOpen, accessOpen := asked[KindWriteLost] && userWrote, asked[KindAccess] && common
	switch {
	case named && a.Auth == anonymous && b.Auth == anonymous:
		out.Unattributed = map[string]int{} // the same user: a loss is a loss
	case named && a.Auth != b.Auth && (lossOpen || accessOpen):
		detail := fmt.Sprintf("the snapshots were taken with different logins (old %s, new %s), so it cannot be told whether %s; take both with the same login", a.Auth, b.Auth, what)
		if len(userOnly) > 0 {
			detail += "; " + only + " on " + some(userOnly)
		}
		out.Problems = append(out.Problems, Problem{Code: ProblemUserContext, Incomplete: true, Detail: detail})
		open[KindWriteLost], open[KindAccess] = open[KindWriteLost] || lossOpen, open[KindAccess] || accessOpen
	case len(userOnly) > 0:
		out.Problems = append(out.Problems, Problem{Code: ProblemUserContext, Incomplete: true, Detail: only + ", and the files do not record which user it was, so another user may be the reason; if both were the same user, --allow-incomplete counts it: " + some(userOnly)})
		for kind := range out.Unattributed {
			open[kind] = true
		}
	default:
		out.AssumesSameUser = lossOpen || accessOpen
	}
	if len(unread) > 0 {
		whether := "write access was lost"
		if asked[KindAccess] {
			whether = "they changed"
		}
		out.Problems = append(out.Problems, Problem{Code: ProblemAccessUnread, Incomplete: true, Detail: "the access rights could not be read, so it cannot be told whether " + whether + ": " + some(unread)})
	}
	if len(noShape) > 0 {
		out.Problems = append(out.Problems, Problem{Code: ProblemShapeUnread, Incomplete: true, Detail: "the array form could not be read, so it cannot be told whether it changed: " + some(noShape)})
	}
	for kind, is := range open {
		if is {
			out.Kinds = append(out.Kinds, kind)
		}
	}
	slices.Sort(out.Kinds)
	return out
}

// userChange returns the kind of a change that only the session's level
// shows, or "" when there is none or the server's own level explains it.
func userChange(oldF *File, prev Item, newF *File, it Item) string {
	if !readAccess(oldF, prev, FieldUserAccessLevel) || !readAccess(newF, it, FieldUserAccessLevel) || prev.UserAccessLevel == it.UserAccessLevel {
		return ""
	}
	if lostWrite(oldF, prev, newF, it, FieldUserAccessLevel) {
		if lostWrite(oldF, prev, newF, it, FieldAccessLevel) {
			return ""
		}
		return KindWriteLost
	}
	if readAccess(oldF, prev, FieldAccessLevel) && readAccess(newF, it, FieldAccessLevel) && prev.AccessLevel != it.AccessLevel {
		return ""
	}
	return KindAccess
}

// shapeUnknown reports whether a changed array form could go unseen. ValueRank
// is mandatory for a variable. ArrayDimensions is optional: when a server does
// not have it, that is no failed read, unless the other file states a size. A
// failed read of it matters for everything but a single value.
func shapeUnknown(prev, it Item) bool {
	if prev.ValueRank == nil || it.ValueRank == nil {
		return true
	}
	const scalar = -1
	failed := slices.Contains(prev.ShapeUnread, FieldArrayDimensions) || slices.Contains(it.ShapeUnread, FieldArrayDimensions)
	if failed && (*prev.ValueRank != scalar || *it.ValueRank != scalar) {
		return true
	}
	stated := func(d *[]uint32) bool { return d != nil && len(*d) > 0 }
	return prev.ArrayDimensions == nil && stated(it.ArrayDimensions) || it.ArrayDimensions == nil && stated(prev.ArrayDimensions)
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
