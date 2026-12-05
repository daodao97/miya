package widgets

import (
	"fmt"
	"strings"

	projectgit "miya/internal/project/git"
	"miya/internal/project/worktree"
	"miya/locales"
)

func GitSummary(st projectgit.RepoStatus) string {
	var lines []string
	head := st.HeadLabel()
	if st.Detached {
		lines = append(lines, fmt.Sprintf(locales.T("Detached HEAD: %s"), head))
	} else {
		line := fmt.Sprintf(locales.T("Branch: %s"), head)
		if st.Upstream != "" {
			line += " (" + st.Upstream + ")"
		}
		lines = append(lines, line)
	}
	if st.Ahead > 0 || st.Behind > 0 {
		var ab []string
		if st.Ahead > 0 {
			ab = append(ab, fmt.Sprintf(locales.T("Ahead %d"), st.Ahead))
		}
		if st.Behind > 0 {
			ab = append(ab, fmt.Sprintf(locales.T("Behind %d"), st.Behind))
		}
		lines = append(lines, strings.Join(ab, " · "))
	}
	if st.TotalChanges() > 0 {
		var ch []string
		if st.Conflicted > 0 {
			ch = append(ch, fmt.Sprintf(locales.T("Conflicted %d"), st.Conflicted))
		}
		if st.Staged > 0 {
			ch = append(ch, fmt.Sprintf(locales.T("Staged %d"), st.Staged))
		}
		if st.Unstaged > 0 {
			ch = append(ch, fmt.Sprintf(locales.T("Modified %d"), st.Unstaged))
		}
		if st.Untracked > 0 {
			ch = append(ch, fmt.Sprintf(locales.T("Untracked %d"), st.Untracked))
		}
		lines = append(lines, strings.Join(ch, " · "))
	} else {
		lines = append(lines, locales.T("Working tree clean"))
	}
	return strings.Join(lines, "\n")
}

func WorktreeIntegrationLabel(row worktree.Integration) string {
	var label string
	switch row.State {
	case worktree.NeedsMerge:
		label = fmt.Sprintf(locales.T("Commits missing from %s"), row.Target)
	case worktree.NeedsPush:
		label = fmt.Sprintf(locales.T("Commits missing from the last known %s"), row.Upstream)
	case worktree.NeedsSync:
		label = fmt.Sprintf(locales.T("Local %s is missing commits already in the last known %s"), row.Target, row.Upstream)
	case worktree.Integrated:
		label = fmt.Sprintf(locales.T("Included in %s and the last known %s"), row.Target, row.Upstream)
	case worktree.InLocalTarget:
		label = fmt.Sprintf(locales.T("Included in local %s (remote status unknown)"), row.Target)
	default:
		label = locales.T("Integration status needs review")
	}
	if row.Dirty {
		label = locales.T("Uncommitted changes") + " · " + label
	}
	return label
}
