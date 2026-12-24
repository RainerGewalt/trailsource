package snapshotfile

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/RainerGewalt/trailsource/internal/inventory"
)

// right is a bit of AccessLevel and UserAccessLevel (OPC 10000-3,
// AccessLevelType) whose loss is a kind of change of its own: a client that
// used the right gets an error from then on.
type right struct {
	bit  uint8
	lost string // kind of change
	name string
}

var rights = []right{
	{1 << 0, KindReadLost, "read"},   // CurrentRead
	{1 << 1, KindWriteLost, "write"}, // CurrentWrite
}

const currentWrite = 1 << 1

// Rights writes the two rights of an access level in two characters, "rw",
// "r-", "-w" or "--". The other bits (history, status, timestamp) are not in it.
func Rights(level uint8) string {
	out := []byte("--")
	for i, r := range rights {
		if level&r.bit != 0 {
			out[i] = r.name[0]
		}
	}
	return string(out)
}

// Levels returns both values of a changed access level; ok is false for every
// other field.
func Levels(c inventory.Change) (before, after uint8, ok bool) {
	if c.Field != FieldAccessLevel && c.Field != FieldUserAccessLevel {
		return 0, 0, false
	}
	o, errO := strconv.ParseUint(c.Old, 10, 8)
	n, errN := strconv.ParseUint(c.New, 10, 8)
	return uint8(o), uint8(n), errO == nil && errN == nil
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

// mayHold reports whether a level had a right as far as the file can tell: an
// unread level may have had it, except that a session is never allowed more
// than the server allows in general.
func mayHold(f *File, it Item, field string, bit uint8) bool {
	if readAccess(f, it, field) {
		return accessOf(it, field)&bit != 0
	}
	return field == FieldAccessLevel || mayHold(f, it, FieldAccessLevel, bit)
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
	// AssumesSameUser says what holds only under the assumption that both
	// logins were the same user; "" when nothing rests on it.
	AssumesSameUser string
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
	m := match(oldItems, newItems)
	out := Undecided{Unattributed: map[string]int{}}
	open, held, unreadLoss := map[string]bool{}, map[string]bool{}, map[string]bool{}
	var unread, userOnly, noShape []string
	common := len(m.pairs) > 0
	for _, p := range m.pairs {
		prev, it := p.old, p.new
		for _, r := range rights {
			held[r.lost] = held[r.lost] || asked[r.lost] && mayHold(oldF, prev, FieldUserAccessLevel, r.bit)
		}
		doubt := false
		for _, field := range []string{FieldAccessLevel, FieldUserAccessLevel} {
			newRead := readAccess(newF, it, field)
			if readAccess(oldF, prev, field) && newRead {
				continue
			}
			// A loss is possible only if the level may have held the right
			// before and is not known to hold it now.
			for _, r := range rights {
				if asked[r.lost] && mayHold(oldF, prev, field, r.bit) && (!newRead || accessOf(it, field)&r.bit == 0) {
					open[r.lost], unreadLoss[r.lost], doubt = true, true, true
				}
			}
			if asked[KindAccess] {
				open[KindAccess], doubt = true, true
			}
		}
		if doubt {
			unread = append(unread, it.BrowsePath)
		}
		counted := false
		for _, kind := range userChange(oldF, prev, newF, it) {
			if asked[kind] {
				out.Unattributed[kind]++
				counted = true
			}
		}
		if counted {
			userOnly = append(userOnly, it.BrowsePath)
		}
		if asked[KindShape] && !oldF.FromState && !newF.FromState && shapeUnknown(prev, it) {
			noShape = append(noShape, it.BrowsePath)
			open[KindShape] = true
		}
	}

	a, b := oldF.Session, newF.Session
	named := a != nil && b != nil
	lossOpen, accessOpen := lostAccess(held) != "", asked[KindAccess] && common
	what, only := "a user lost "+lostAccess(held), "only the session lost "+lostAccess(present(out.Unattributed))
	assumed := "no user lost " + lostAccess(held)
	if asked[KindAccess] {
		what, only, assumed = "the rights of a user changed", "only the rights of the session changed", "the rights of a user did not change otherwise"
	}
	switch {
	case named && a.Auth == anonymous && b.Auth == anonymous:
		out.Unattributed = map[string]int{} // the same user: a loss is a loss
	case named && a.Auth != b.Auth && (lossOpen || accessOpen):
		detail := fmt.Sprintf("the snapshots were taken with different logins (old %s, new %s), so it cannot be told whether %s; take both with the same login", a.Auth, b.Auth, what)
		if len(userOnly) > 0 {
			detail += "; " + only + " on " + some(userOnly)
		}
		out.Problems = append(out.Problems, Problem{Code: ProblemUserContext, Incomplete: true, Detail: detail})
		for kind, was := range held {
			open[kind] = open[kind] || was
		}
		open[KindAccess] = open[KindAccess] || accessOpen
	case len(userOnly) > 0:
		out.Problems = append(out.Problems, Problem{Code: ProblemUserContext, Incomplete: true, Detail: only + ", and the files do not record which user it was, so another user may be the reason; if both were the same user, --allow-incomplete counts it: " + some(userOnly)})
		for kind := range out.Unattributed {
			open[kind] = true
		}
	case lossOpen || accessOpen:
		out.AssumesSameUser = assumed
	}
	if len(unread) > 0 {
		whether := lostAccess(unreadLoss) + " was lost"
		if asked[KindAccess] {
			whether = "they changed"
		}
		out.Problems = append(out.Problems, Problem{Code: ProblemAccessUnread, Incomplete: true, Detail: "the access rights could not be read, so it cannot be told whether " + whether + ": " + some(unread)})
	}
	if len(noShape) > 0 {
		out.Problems = append(out.Problems, Problem{Code: ProblemShapeUnread, Incomplete: true, Detail: "the array form could not be read, so it cannot be told whether it changed: " + some(noShape)})
	}
	// With unresolved among the kinds, these entries fail like every other
	// certain change. Without it, they may hide any of the kinds asked for.
	if len(m.unresolved) > 0 && !asked[KindUnresolved] {
		var which []string
		for _, u := range m.unresolved {
			which = append(which, u.String())
		}
		out.Problems = append(out.Problems, Problem{Code: ProblemUnresolved, Incomplete: true, Detail: "it cannot be told which variable became which: " + some(which)})
		for _, k := range kinds {
			open[k] = true
		}
	}
	for kind, is := range open {
		if is {
			out.Kinds = append(out.Kinds, kind)
		}
	}
	slices.Sort(out.Kinds)
	return out
}

func present(counts map[string]int) map[string]bool {
	out := map[string]bool{}
	for kind, n := range counts {
		out[kind] = n > 0
	}
	return out
}

// lostAccess names the rights whose loss is among the kinds: "read access",
// "write access", "read or write access", or "" for none.
func lostAccess(kinds map[string]bool) string {
	var names []string
	for _, r := range rights {
		if kinds[r.lost] {
			names = append(names, r.name)
		}
	}
	if len(names) == 0 {
		return ""
	}
	return strings.Join(names, " or ") + " access"
}

// userChange returns the kinds of a change that only the session's level
// shows; none when there is no change or the server's own level explains it.
func userChange(oldF *File, prev Item, newF *File, it Item) []string {
	if !readAccess(oldF, prev, FieldUserAccessLevel) || !readAccess(newF, it, FieldUserAccessLevel) || prev.UserAccessLevel == it.UserAccessLevel {
		return nil
	}
	var kinds []string
	loss := false
	for _, r := range rights {
		if lost(oldF, prev, newF, it, FieldUserAccessLevel, r.bit) {
			loss = true
			if !lost(oldF, prev, newF, it, FieldAccessLevel, r.bit) {
				kinds = append(kinds, r.lost)
			}
		}
	}
	if loss {
		return kinds
	}
	if readAccess(oldF, prev, FieldAccessLevel) && readAccess(newF, it, FieldAccessLevel) && prev.AccessLevel != it.AccessLevel {
		return nil
	}
	return []string{KindAccess}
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

// lost reports whether both files read this level and it no longer holds the
// right.
func lost(oldF *File, prev Item, newF *File, it Item, field string, bit uint8) bool {
	return readAccess(oldF, prev, field) && readAccess(newF, it, field) &&
		accessOf(prev, field)&bit != 0 && accessOf(it, field)&bit == 0
}

// some joins the first few names, so that a message stays readable.
func some(names []string) string {
	const most = 5
	if len(names) <= most {
		return strings.Join(names, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(names[:most], ", "), len(names)-most)
}
