package assistant

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"eddystone/internal/database"
)

// buildUpDays is how far back a rising feeling is looked for.
const buildUpDays = 14

// buildingUp finds feelings (each about one person or topic) rated three or more times in the last
// buildUpDays days that have climbed at least 2 points to 5 or more without dropping back by more
// than a point. Same-day ratings merge: the user's own over an estimate, then the highest.
func buildingUp(points []database.FeelingPoint, now time.Time) []string {
	since := now.AddDate(0, 0, -buildUpDays)
	type day struct {
		date  string
		value int
		rated bool
	}
	series := map[string][]day{}
	var keys []string
	for _, p := range points {
		if p.Date.Before(since) || p.Date.After(now) {
			continue
		}
		key := strings.ToLower(p.Name)
		if p.About != "" {
			key += " about " + p.About
		}
		d := p.Date.In(now.Location()).Format("2006-01-02")
		ds := series[key]
		if len(ds) == 0 {
			keys = append(keys, key)
		}
		if i := slices.IndexFunc(ds, func(x day) bool { return x.date == d }); i >= 0 {
			switch {
			case p.Rated && !ds[i].rated:
				ds[i] = day{d, p.Intensity, true}
			case p.Rated == ds[i].rated:
				ds[i].value = max(ds[i].value, p.Intensity)
			}
		} else {
			ds = append(ds, day{d, p.Intensity, p.Rated})
		}
		series[key] = ds
	}
	slices.Sort(keys)
	var out []string
	for _, k := range keys {
		ds := series[k]
		slices.SortFunc(ds, func(a, b day) int { return strings.Compare(a.date, b.date) })
		if len(ds) < 3 || ds[len(ds)-1].value < 5 || ds[len(ds)-1].value-ds[0].value < 2 {
			continue
		}
		steady, rated := true, 0
		vals := make([]string, len(ds))
		for i, d := range ds {
			if i > 0 && d.value < ds[i-1].value-1 {
				steady = false
			}
			if d.rated {
				rated++
			}
			vals[i] = fmt.Sprint(d.value)
		}
		if !steady {
			continue
		}
		source := "your estimates"
		switch rated {
		case len(ds):
			source = "their own ratings"
		case 0:
		default:
			source = "partly their own ratings"
		}
		out = append(out, fmt.Sprintf("%s: %s, from %s to %s (%s)", k, strings.Join(vals, " → "), ds[0].date, ds[len(ds)-1].date, source))
	}
	return out
}

// feelingBalance notes a basic feeling family that has hardly come up while another often has,
// over the last 60 days, or "" when nothing stands out.
func feelingBalance(points []database.FeelingPoint, now time.Time) string {
	fams := database.FeelingFamilies(points, now.AddDate(0, 0, -60))
	var often, rare []string
	for _, f := range fams {
		switch {
		case f.Count >= 8:
			often = append(often, fmt.Sprintf("%s %d times", f.Family, f.Count))
		case f.Count <= 1:
			rare = append(rare, f.Family)
		}
	}
	if len(often) == 0 || len(rare) == 0 {
		return ""
	}
	return fmt.Sprintf("Over the last 60 days their session notes name %s, but %s hardly or never.", strings.Join(often, " and "), strings.Join(rare, ", "))
}

// feelingsBlock is what Eddy is told about feelings beyond the notes: the user's ratings this
// session, feelings building up, and families that rarely come up.
func feelingsBlock(c Context) string {
	var b strings.Builder
	if len(c.RatingsThisSession) > 0 {
		b.WriteString("\n\n<ratings_this_session>\nFeelings they rated themselves this session when you offered a rating card (0-10); treat these as their own numbers, and the session note will too.\n")
		for _, r := range c.RatingsThisSession {
			about := ""
			if r.About != "" {
				about = " about " + r.About
			}
			fmt.Fprintf(&b, "- %s%s: %d\n", r.Name, about, r.Intensity)
		}
		b.WriteString("</ratings_this_session>")
	}
	if len(c.BuildingUp) > 0 {
		b.WriteString("\n\n<building_up>\nThese feelings have been climbing across recent sessions:\n")
		for _, l := range c.BuildingUp {
			fmt.Fprintf(&b, "- %s\n", l)
		}
		b.WriteString("If one connects to what they bring, you may point it out once, plainly, while there's still room to say something about it. Say whether the numbers are their own ratings or your estimates, which can be off by a point or two. Don't diagnose or predict.\n</building_up>")
	}
	if c.FeelingBalance != "" {
		b.WriteString("\n\n<feeling_balance>\n")
		b.WriteString(c.FeelingBalance)
		b.WriteString(" Don't present this as a finding. Only if it fits what they're describing (say, being treated unfairly while naming only guilt), you may gently wonder aloud about the quieter feeling.\n</feeling_balance>")
	}
	return b.String()
}
