package githost

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"
	appgithost "github.com/igorzygin/go-chamber/internal/app/githost"
	"golang.org/x/sync/errgroup"
)

const activityPageSize = 30

type activityActor struct {
	ID       int64     `json:"id"`
	Login    string    `json:"login"`
	Username string    `json:"username"`
	Name     string    `json:"name"`
	Date     time.Time `json:"date"`
}

func (actor activityActor) display() string { return cmp.Or(actor.Login, actor.Username, actor.Name) }

type hostedComment struct {
	ID             int64         `json:"id"`
	Body           string        `json:"body"`
	User           activityActor `json:"user"`
	Author         activityActor `json:"author"`
	IssueURL       string        `json:"issue_url"`
	PullRequestURL string        `json:"pull_request_url"`
	Created        time.Time     `json:"created_at"`
	Updated        string        `json:"updated_at"`
	Path           string        `json:"path"`
	Line           int           `json:"line"`
	InReplyTo      int64         `json:"in_reply_to_id"`
	System         bool          `json:"system"`
	Internal       bool          `json:"internal"`
	Position       *struct {
		NewPath string `json:"new_path"`
		OldPath string `json:"old_path"`
		NewLine int    `json:"new_line"`
		OldLine int    `json:"old_line"`
	} `json:"position"`
}

func (n hostedComment) actor() activityActor {
	if n.User.ID != 0 {
		return n.User
	}
	return n.Author
}

func commentVersion(updated, text string) string {
	sum := sha256.Sum256([]byte(updated + "\x00" + text))
	return hex.EncodeToString(sum[:])
}

func (n hostedComment) activity(ref app.PullRequestRef, kind string, viewer int64) appgithost.PullRequestActivityItem {
	suffix := strconv.FormatInt(n.ID, 10)
	item := appgithost.PullRequestActivityItem{Kind: "comment", ID: kind + "-" + suffix, Author: n.actor().display(), Body: n.Body,
		Date: n.Created, Path: n.Path, Line: n.Line}
	switch kind {
	case "comment":
		item.URL = ref.URL + "#issuecomment-" + suffix
	case "inline":
		item.URL = ref.URL + "#discussion_r" + suffix
		item.CanReply = viewer > 0
		if n.InReplyTo > 0 {
			item.Parent = "inline-" + strconv.FormatInt(n.InReplyTo, 10)
		}
	case "note":
		item.URL = ref.URL + "#note_" + suffix
		if n.Position != nil {
			item.Path = cmp.Or(n.Position.NewPath, n.Position.OldPath)
			item.Line = cmp.Or(n.Position.NewLine, n.Position.OldLine)
		}
	}
	if n.System {
		item.Kind = "event"
		item.CanReply = false
		if kind == "note" && !n.Internal {
			item.Reference = gitLabTimelineReference(ref.Repository, n.Body)
			if item.Reference != nil {
				item.Body = "mentioned this item in"
			}
		}
	}
	if !n.System && !n.Internal && viewer > 0 && n.actor().ID == viewer {
		item.Version = commentVersion(n.Updated, n.Body)
	}
	return item
}

type activityReader func(context.Context, string, any) error

func (c CLI) activityReader(dir, cli, host string) activityReader {
	read := c.read
	if read == nil {
		read = readAPI
	}
	return func(ctx context.Context, endpoint string, data any) error {
		raw, err := read(ctx, dir, cli, host, endpoint)
		if err != nil {
			return err
		}
		if err := json.Unmarshal([]byte(raw), data); err != nil {
			return fmt.Errorf("%w: the host response could not be read", app.ErrPullRequestUnavailable)
		}
		return nil
	}
}

func (c CLI) ReadPullRequestActivity(ctx context.Context, root string, ref app.PullRequestRef, page int) (appgithost.PullRequestActivityPage, error) {
	cli, endpoint := pullRequestEndpoint(ref)
	if cli == "" {
		return appgithost.PullRequestActivityPage{}, app.ErrInvalidPullRequest
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	query := fmt.Sprintf("?per_page=%d&page=%d", activityPageSize, page)
	read := c.activityReader(root, cli, ref.Host)
	var result appgithost.PullRequestActivityPage
	var err error
	if cli == "gh" {
		result, err = readGitHubActivity(ctx, read, ref, endpoint, query)
	} else {
		result, err = readGitLabActivity(ctx, read, ref, endpoint, query)
	}
	if err != nil {
		return appgithost.PullRequestActivityPage{}, err
	}
	slices.SortStableFunc(result.Items, func(left, right appgithost.PullRequestActivityItem) int { return left.Date.Compare(right.Date) })
	return result, nil
}

func githubIssue(ref app.PullRequestRef) string {
	return "repos/" + ref.Repository + "/issues/" + strconv.FormatInt(ref.Number, 10)
}

type githubTimelineEvent struct {
	hostedComment
	Event     string                `json:"event"`
	State     string                `json:"state"`
	SHA       string                `json:"sha"`
	Commit    string                `json:"commit_id"`
	Message   string                `json:"message"`
	Submitted time.Time             `json:"submitted_at"`
	Committer activityActor         `json:"committer"`
	Actor     activityActor         `json:"actor"`
	Source    githubReferenceSource `json:"source"`
}

func readGitHubActivity(ctx context.Context, read activityReader, ref app.PullRequestRef, endpoint, query string) (appgithost.PullRequestActivityPage, error) {
	var timeline []githubTimelineEvent
	var inline []hostedComment
	viewer, err := loadActivityPage(ctx, read, githubIssue(ref)+"/timeline"+query, &timeline, endpoint+"/comments"+query, &inline)
	if err != nil {
		return appgithost.PullRequestActivityPage{}, err
	}
	items := githubTimelineActivity(ref, appgithost.GitBoardPullRequests, timeline, viewer)
	for _, note := range inline {
		items = append(items, note.activity(ref, "inline", viewer))
	}
	return appgithost.PullRequestActivityPage{Items: items, More: len(timeline) == activityPageSize || len(inline) == activityPageSize, CanComment: viewer > 0}, nil
}

func githubTimelineActivity(ref app.PullRequestRef, kind appgithost.GitBoardKind, timeline []githubTimelineEvent, viewer int64) []appgithost.PullRequestActivityItem {
	items := make([]appgithost.PullRequestActivityItem, 0, len(timeline))
	for _, event := range timeline {
		suffix := strconv.FormatInt(event.ID, 10)
		switch event.Event {
		case "commented":
			items = append(items, event.activity(ref, "comment", viewer))
		case "cross-referenced":
			if item, ok := githubTimelineReference(event.Source, event.Created, event.Actor.display()); ok && item.Reference.URL != ref.URL {
				items = append(items, item)
			}
		case "committed":
			if isCommit(event.SHA) {
				date := event.Committer.Date
				if date.IsZero() {
					date = event.Author.Date
				}
				items = append(items, commitActivity(event.SHA, event.Author.display(), event.Message, date, ref.URL+"/commits/"+event.SHA))
			}
		case "reviewed":
			if !event.Submitted.IsZero() {
				items = append(items, appgithost.PullRequestActivityItem{ID: "review-" + suffix, Kind: "review", Date: event.Submitted,
					Author: event.User.display(), Body: event.Body, Commit: event.Commit, Verdict: strings.ToLower(event.State), URL: ref.URL + "#pullrequestreview-" + suffix})
			}
		case "closed", "reopened", "merged", "head_ref_force_pushed":
			items = append(items, appgithost.PullRequestActivityItem{ID: "event-" + suffix, Kind: "event", Date: event.Created, Author: event.Actor.display(),
				Body: githubActivityLabel(event.Event, kind), URL: ref.URL + "#event-" + suffix})
		}
	}
	return items
}

func githubActivityLabel(event string, kind appgithost.GitBoardKind) string {
	if event == "head_ref_force_pushed" {
		return "force-pushed the source branch"
	}
	if kind == appgithost.GitBoardIssues {
		return event + " this issue"
	}
	return event + " this pull request"
}

func readGitLabActivity(ctx context.Context, read activityReader, ref app.PullRequestRef, endpoint, query string) (appgithost.PullRequestActivityPage, error) {
	var discussions []gitLabDiscussion
	var commits []struct {
		ID     string    `json:"id"`
		Author string    `json:"author_name"`
		Title  string    `json:"title"`
		Date   time.Time `json:"committed_date"`
	}
	viewer, err := loadActivityPage(ctx, read, endpoint+"/discussions"+query, &discussions, endpoint+"/commits"+query, &commits)
	if err != nil {
		return appgithost.PullRequestActivityPage{}, err
	}
	items := make([]appgithost.PullRequestActivityItem, 0, len(commits)+len(discussions))
	for _, commit := range commits {
		if isCommit(commit.ID) {
			items = append(items, commitActivity(commit.ID, commit.Author, commit.Title, commit.Date,
				"https://gitlab.com/"+ref.Repository+"/-/commit/"+commit.ID))
		}
	}
	items = append(items, gitLabDiscussionActivity(ref, discussions, viewer)...)
	return appgithost.PullRequestActivityPage{Items: items, More: len(discussions) == activityPageSize || len(commits) == activityPageSize, CanComment: viewer > 0}, nil
}

func gitLabDiscussionActivity(ref app.PullRequestRef, discussions []gitLabDiscussion, viewer int64) []appgithost.PullRequestActivityItem {
	var items []appgithost.PullRequestActivityItem
	for _, discussion := range discussions {
		for i, note := range discussion.Notes {
			item := note.activity(ref, "note", viewer)
			item.Discussion = discussion.ID
			item.CanReply = viewer > 0 && gitLabDiscussionID.MatchString(discussion.ID) && !discussion.Notes[0].System &&
				!discussion.Notes[0].Internal && !note.System && !note.Internal
			if i > 0 {
				item.Parent = "note-" + strconv.FormatInt(discussion.Notes[0].ID, 10)
			}
			items = append(items, item)
		}
	}
	return items
}

func loadActivityPage(ctx context.Context, read activityReader, first string, primary any, second string, secondary any) (int64, error) {
	group, ctx := errgroup.WithContext(ctx)
	var viewer activityActor
	group.Go(func() error {
		// The host may expose public activity without an authenticated viewer.
		var user activityActor
		if err := read(ctx, "user", &user); err == nil {
			viewer = user
		}
		return nil
	})
	group.Go(func() error { return read(ctx, first, primary) })
	group.Go(func() error { return read(ctx, second, secondary) })
	err := group.Wait()
	return viewer.ID, err
}

func commitActivity(sha, author, message string, date time.Time, url string) appgithost.PullRequestActivityItem {
	title, _, _ := strings.Cut(message, "\n")
	return appgithost.PullRequestActivityItem{ID: "commit-" + sha, Kind: "commit", Author: author, Body: title, Date: date, URL: url, Commit: sha}
}

func (c CLI) ChangePullRequestComment(ctx context.Context, root string, ref app.PullRequestRef, change appgithost.PullRequestCommentChange) (*appgithost.PullRequestActivityItem, error) {
	cli, endpoint := pullRequestEndpoint(ref)
	return c.changeHostedComment(ctx, root, cli, endpoint, ref, change)
}

func (c CLI) changeHostedComment(ctx context.Context, root, cli, endpoint string, ref app.PullRequestRef, change appgithost.PullRequestCommentChange) (*appgithost.PullRequestActivityItem, error) {
	kind, number := parseActivityCommentID(change.ID)
	if number == 0 {
		return nil, app.ErrInvalidPullRequest
	}
	id := strconv.FormatInt(number, 10)
	commentPath, belongsTo, method := commentResource(cli, endpoint, ref, kind, id)
	if commentPath == "" {
		return nil, app.ErrInvalidPullRequest
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	read := c.activityReader(root, cli, ref.Host)
	var viewer activityActor
	if err := read(ctx, "user", &viewer); err != nil {
		return nil, appgithost.ErrPullRequestCommentForbidden
	}
	var current hostedComment
	if err := read(ctx, commentPath, &current); err != nil {
		return nil, err
	}
	if current.ID != number || current.System || current.Internal || viewer.ID < 1 || current.actor().ID != viewer.ID || !belongsTo(current) {
		return nil, appgithost.ErrPullRequestCommentForbidden
	}
	if commentVersion(current.Updated, current.Body) != change.Version {
		return nil, appgithost.ErrPullRequestCommentChanged
	}
	var payload []byte
	if change.Body == nil {
		method = "DELETE"
	} else {
		body := *change.Body
		if cli == "glab" {
			body = gitLabNoteText(body)
		}
		var err error
		payload, err = json.Marshal(map[string]string{"body": body})
		if err != nil {
			return nil, err
		}
	}
	send := c.activityWrite
	if send == nil {
		send = sendAPI
	}
	status, raw, err := send(ctx, root, cli, ref.Host, method, commentPath, payload)
	switch {
	case status == 409 || status == 412:
		return nil, appgithost.ErrPullRequestCommentChanged
	case status == 401 || status == 403:
		return nil, appgithost.ErrPullRequestCommentForbidden
	case err != nil || status < 200 || status >= 300:
		return nil, fmt.Errorf("%w: the host change could not be confirmed. Refresh the activity", app.ErrPullRequestUnavailable)
	}
	if method == "DELETE" {
		return nil, nil
	}
	var updated hostedComment
	if err := json.Unmarshal([]byte(raw), &updated); err != nil || updated.ID != number {
		return nil, fmt.Errorf("%w: the host update could not be confirmed. Refresh the activity", app.ErrPullRequestUnavailable)
	}
	item := updated.activity(ref, kind, viewer.ID)
	return &item, nil
}

func parseActivityCommentID(id string) (string, int64) {
	kind, digits, ok := strings.Cut(id, "-")
	number, err := strconv.ParseInt(digits, 10, 64)
	if !ok || err != nil || number < 1 || digits != strconv.FormatInt(number, 10) {
		return "", 0
	}
	return kind, number
}

func commentResource(cli, endpoint string, ref app.PullRequestRef, kind, id string) (string, func(hostedComment) bool, string) {
	switch {
	case cli == "gh" && kind == "comment":
		return "repos/" + ref.Repository + "/issues/comments/" + id, func(n hostedComment) bool {
			return strings.EqualFold(n.IssueURL, "https://api.github.com/"+githubIssue(ref))
		}, "PATCH"
	case cli == "gh" && kind == "inline":
		return "repos/" + ref.Repository + "/pulls/comments/" + id, func(n hostedComment) bool {
			return strings.EqualFold(n.PullRequestURL, "https://api.github.com/"+endpoint)
		}, "PATCH"
	case cli == "glab" && kind == "note":
		return endpoint + "/notes/" + id, func(hostedComment) bool { return true }, "PUT"
	default:
		return "", nil, ""
	}
}
