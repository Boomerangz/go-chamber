package githost

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	appgithost "github.com/igorzygin/go-chamber/internal/app/githost"
)

type githubBoardSearchTerms struct {
	words                   []string
	explicit, state, people bool
	noLabels                bool
	labels                  map[string]bool
	includeRepos, omitRepos map[string]bool
	sort, order             string
}

func parseGitHubBoardSearch(input string) (githubBoardSearchTerms, error) {
	terms := githubBoardSearchTerms{
		labels: make(map[string]bool), includeRepos: make(map[string]bool), omitRepos: make(map[string]bool),
		sort: "updated", order: "desc",
	}
	words, quoted := githubSearchWords(input)
	for _, word := range words {
		name, raw, ok := strings.Cut(word, ":")
		if !ok || raw == "" {
			terms.words = append(terms.words, word)
			continue
		}
		key := strings.ToLower(strings.TrimPrefix(name, "-"))
		if !githubIssueQualifier(key) {
			terms.words = append(terms.words, word)
			continue
		}
		terms.explicit = true
		value := strings.ToLower(githubSearchValue(raw))
		switch key {
		case "repo":
			scope := terms.includeRepos
			if strings.HasPrefix(name, "-") {
				scope = terms.omitRepos
			}
			scope[value] = true
			continue
		case "sort":
			if field, order, ok := githubBoardSort(value); ok {
				terms.sort, terms.order = field, order
				continue
			}
		case "is":
			terms.state = terms.state || value == "open" || value == "closed" || value == "merged" || value == "unmerged"
		case "state":
			terms.state = true
		case "author", "assignee", "mentions", "review-requested", "reviewed-by", "team-review-requested", "involves", "commenter":
			terms.people = true
		case "no", "has":
			terms.people = terms.people || value == "assignee"
			terms.noLabels = terms.noLabels || key == "no" && value == "label"
		case "label", "labels":
			if strings.HasPrefix(raw, `"`) {
				terms.labels[value] = true
			} else {
				for label := range strings.SplitSeq(value, ",") {
					terms.labels[label] = true
				}
			}
			word = strings.TrimSuffix(strings.ToLower(name), "s") + ":" + raw
		}
		terms.words = append(terms.words, word)
	}
	if quoted && terms.explicit {
		return githubBoardSearchTerms{}, fmt.Errorf("%w: close the quotation marks in the search", appgithost.ErrInvalidGitBoard)
	}
	return terms, nil
}

func githubIssueQualifier(name string) bool {
	switch name {
	case "is", "state", "type", "in", "repo", "user", "org", "sort",
		"author", "assignee", "mentions", "commenter", "involves", "team",
		"label", "labels", "milestone", "project", "category", "has", "no",
		"created", "updated", "closed", "merged", "comments", "interactions", "reactions",
		"head", "base", "status", "review", "reviewed-by", "review-requested", "team-review-requested",
		"draft", "archived", "linked", "reason", "language":
		return true
	default:
		return false
	}
}

func (terms githubBoardSearchTerms) repositories(repositories []appgithost.HostedRepository) ([]appgithost.HostedRepository, error) {
	for name := range terms.includeRepos {
		if !slices.ContainsFunc(repositories, func(repo appgithost.HostedRepository) bool { return strings.EqualFold(repo.Repository, name) }) {
			return nil, fmt.Errorf("%w: repo: must name a readable repository in the current selection", appgithost.ErrInvalidGitBoard)
		}
	}
	selected := make([]appgithost.HostedRepository, 0, len(repositories))
	for _, repo := range repositories {
		name := strings.ToLower(repo.Repository)
		if (len(terms.includeRepos) == 0 || terms.includeRepos[name]) && !terms.omitRepos[name] {
			selected = append(selected, repo)
		}
	}
	return selected, nil
}

func (terms githubBoardSearchTerms) query(q appgithost.GitBoardQuery, repos []appgithost.HostedRepository) string {
	parts := make([]string, 0, len(repos)+5)
	for _, repo := range repos {
		parts = append(parts, "repo:"+repo.Repository)
	}
	kind := "issue"
	if q.Kind == appgithost.GitBoardPullRequests {
		kind = "pr"
	}
	parts = append(parts, "is:"+kind)
	if q.State != "all" && !terms.state {
		parts = append(parts, "is:"+q.State)
	}
	if q.Search != "" && !terms.explicit {
		parts = append(parts, "in:title", githubSearchPhrase(githubSearchValue(q.Search)))
	}
	if !terms.noLabels {
		for _, label := range q.Labels {
			if !terms.labels[strings.ToLower(label)] {
				parts = append(parts, "label:"+githubSearchPhrase(label))
			}
		}
	}
	if !terms.people {
		people := map[string]string{"assigned": "assignee:@me", "created": "author:@me", "review": "review-requested:@me"}
		if filter := people[q.People]; filter != "" {
			parts = append(parts, filter)
		}
	}
	if terms.explicit {
		parts = append(parts, terms.words...)
	}
	return strings.Join(parts, " ")
}

func githubBoardSort(value string) (field, order string, ok bool) {
	if value == "best-match" {
		return "", "", true
	}
	order = "desc"
	field, _ = strings.CutSuffix(value, "-desc")
	if name, ascending := strings.CutSuffix(field, "-asc"); ascending {
		field, order = name, "asc"
	}
	switch field {
	case "comments", "reactions", "reactions-+1", "reactions--1", "reactions-smile", "reactions-thinking_face",
		"reactions-heart", "reactions-tada", "interactions", "created", "updated":
		return field, order, true
	default:
		return "", "", false
	}
}

func githubSearchWords(value string) ([]string, bool) {
	var words []string
	start := 0
	quoted, escaped := false, false
	for at, char := range value {
		switch {
		case escaped:
			escaped = false
		case quoted && char == '\\':
			escaped = true
		case char == '"':
			quoted = !quoted
		case !quoted && unicode.IsSpace(char):
			if at > start {
				words = append(words, value[start:at])
			}
			start = at + utf8.RuneLen(char)
		}
	}
	if start < len(value) {
		words = append(words, value[start:])
	}
	return words, quoted
}

func githubSearchValue(raw string) string {
	if strings.HasPrefix(raw, `"`) && strings.HasSuffix(raw, `"`) && len(raw) > 1 {
		return strings.NewReplacer(`\"`, `"`, `\\`, `\`).Replace(raw[1 : len(raw)-1])
	}
	return raw
}

func githubSearchPhrase(value string) string {
	return `"` + strings.NewReplacer(`"`, `\"`, `\`, `\\`, "\r", " ", "\n", " ").Replace(value) + `"`
}
