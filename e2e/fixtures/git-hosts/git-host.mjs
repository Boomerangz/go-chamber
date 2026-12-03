import { appendFileSync, existsSync, readFileSync, writeFileSync } from 'node:fs'

const [cli, command, ...args] = process.argv.slice(2)
const github = cli === 'gh'
const host = github ? 'github.com' : 'gitlab.com'
const stored = (file) => existsSync(file) ? readFileSync(file, 'utf8') : undefined
const githubRepository = stored('.git/board-group-repository') ?? stored('.git/board-merge-watch-repository') ?? 'acme/review-example'
const boardGroup = JSON.parse(stored('.board-group-fixture') ?? 'null')
const base = '0'.repeat(40)
const moved = github && existsSync('.git/hosted-review-moved')
const head = existsSync('.git/checkout-pr-head') ? readFileSync('.git/checkout-pr-head', 'utf8').trim() : (moved ? 'c' : github ? 'a' : 'b').repeat(40)
const endpoint = args.at(-1)
const request = github ? `repos/${githubRepository}/pulls/17` : 'projects/acme%2Fteam%2Freview-example/merge_requests/17'
const issue = `repos/${githubRepository}/issues/17`
const title = github ? 'Review the GitHub change' : 'Review the GitLab change'
const headBranch = 'remote-feature'
const method = args[args.indexOf('--method') + 1]
const own = { id: 7, name: 'Viewer', username: 'me', login: 'me' }
const other = { id: 8, name: 'Reviewer', username: 'other', login: 'other' }
const date = (minute) => `2025-02-01T10:0${minute}:00Z`
const ownerNoteFile = '.git/activity-owner-note'
const publishedFile = '.git/activity-published-note'
const replyFile = '.git/activity-reply-note'
const replyLog = '.git/hosted-thread-replies'
const discussionID = 'd'.repeat(40)
const note = (id, author, body, minute) => ({ id, author, user: author, body, created_at: date(minute), updated_at: date(minute),
  event: 'commented', issue_url: `https://api.github.com/${issue}` })
const ownNote = () => note(11, own, stored(ownerNoteFile) ?? 'My hosted comment', 2)
const otherNote = note(12, other, 'Another hosted comment', 4)
const listNotes = () => [ownNote(), otherNote, note(57, own, stored(publishedFile), 5)].filter((entry) => entry.body)
const threadRoot = note(21, other, 'Hosted PR thread', 4)
const earlierReply = note(22, other, 'Earlier reply', 5)
const inline = (item) => ({ ...item, pull_request_url: `https://api.github.com/${request}`, path: 'remote.go', line: 1 })
const threadNotes = () => [threadRoot, earlierReply, existsSync(replyFile) ? JSON.parse(stored(replyFile)) : undefined].filter(Boolean)
const discussion = () => ({ id: discussionID, notes: threadNotes() })
const respond = (code, result) => process.stdout.write(`HTTP/2.0 ${code}\r\nContent-Type: application/json\r\n\r\n${result ? JSON.stringify(result) : ''}`)
const suffix = '?per_page=30&page=1'
const boardIssuePath = github ? `repos/${githubRepository}/issues/12` : 'projects/acme%2Fteam%2Freview-example/issues/12'
const boardHostName = github ? 'GitHub' : 'GitLab'
const boardMerge = existsSync('.git/board-merge')
const boardMergeLog = '.git/board-merge-writes'
const boardMergeQueueFile = '.git/board-merge-queue'
const boardMergeQueue = JSON.parse(stored(boardMergeQueueFile) ?? 'null')
const boardMergeQueueLog = '.git/board-merge-queue-writes'
const boardMergeWatchTitle = stored('.git/board-merge-watch-title')
const boardLifecycleFile = '.git/board-lifecycle'
const boardLifecycle = JSON.parse(stored(boardLifecycleFile) ?? 'null')
const boardBranchUpdate = existsSync('.git/board-branch-update')
const boardBranchUpdateLog = '.git/board-branch-update-writes'
const boardChecks = existsSync('.git/board-checks')
const checksHead = existsSync('.git/board-checks-stale') ? 'd'.repeat(40) : head
const gitlabBoardPipelineURL = 'https://gitlab.com/acme/team/review-example/-/'
const boardReferences = existsSync('.git/board-cross-references')
const linkedIssuePath = github ? 'repos/acme/other/issues/42' : 'projects/acme%2Fteam%2Fshared/issues/42'
const linkedIssueTitle = `Cross-repository ${boardHostName} issue`
const githubMention = (number, itemTitle, itemPath, minute, pullRequest) => ({
  event: 'cross-referenced', actor: other, created_at: date(minute),
  source: { type: 'issue', issue: { number, title: itemTitle, html_url: `https://github.com/${itemPath}`, pull_request: pullRequest } },
})
const boardLabelsFile = '.git/board-item-labels'
const fixtureLabels = [
  { id: 1, node_id: 'label_bug', name: 'bug', color: 'd73a4a', description: 'An unexpected behavior' },
  { id: 2, node_id: 'label_feature', name: 'feature', color: 'a2eeef' },
  { id: 3, node_id: 'label_team', name: 'team::review', color: '#0075ca', is_project_label: false },
  { id: 4, node_id: 'label_legacy', name: 'legacy', color: 'bfc6d0', archived: true },
]
const boardLabels = JSON.parse(stored(boardLabelsFile) ?? 'null')
const boardPeopleFile = '.git/board-item-people'
const boardPeople = JSON.parse(stored(boardPeopleFile) ?? 'null')
const fixturePeople = [own, { id: 82, login: 'previous', username: 'previous', name: 'Previous Person' },
  { id: 83, login: 'new-user', username: 'new-user', name: 'New Person' },
  { id: 84, login: 'concurrent', username: 'concurrent', name: 'Concurrent Person' }]
const boardDiscussionFile = '.git/board-discussion'
const boardDiscussionNotes = JSON.parse(stored(boardDiscussionFile) ?? '[]')
const boardDiscussionEndpoint = github ? `${boardIssuePath}/comments` : `${request}/notes`
const boardEditFile = '.git/editable-board'
const boardEdit = existsSync(boardEditFile) ? JSON.parse(stored(boardEditFile)) : undefined
const boardIssue = { number: 12, iid: 12, title: stored('.git/board-group-title') ?? `${boardHostName} retry issue`, state: github ? 'open' : 'opened',
  body: `Description of the ${boardHostName} issue`, description: `Description of the ${boardHostName} issue`, updated_at: date(2),
  repository_url: `https://api.github.com/repos/${githubRepository}`, user: own, author: own, labels: github ? [{ name: 'bug' }] : ['bug'] }
const closedBoardIssue = github && existsSync('.git/board-qualifier-fixture') ? { ...boardIssue, number: 13, title: 'Closed GitHub retry issue',
  state: 'closed', user: other, labels: [{ name: 'build failure' }] } : undefined
const boardPull = { ...boardIssue, number: 17, iid: 17, title, pull_request: {}, source_branch: headBranch, target_branch: 'main' }
if (boardLifecycle) {
  Object.assign(boardPull, { draft: boardLifecycle.draft, node_id: 'PR_17', title: !github && boardLifecycle.draft ? `Draft: ${title}` : title,
    head: { sha: head, ref: headBranch }, base: { sha: base, ref: boardLifecycle.branch },
    sha: head, target_branch: boardLifecycle.branch, user: { ...own, can_merge: true } })
}
if (boardMerge) {
  if (github) Object.assign(boardPull, { head: { sha: head, ref: headBranch }, base: { sha: base, ref: 'main' } })
  else Object.assign(boardPull, { sha: head, user: { ...own, can_merge: true } })
  if (existsSync(boardMergeLog)) {
    boardPull.state = github ? 'closed' : 'merged'
    boardPull.merged_at = date(8)
  }
}
if (boardMergeQueue) boardPull.node_id = 'PR_17'
if (boardMergeWatchTitle) boardPull.title = boardMergeWatchTitle
if (boardPeople) {
  const selected = boardPeople.map((name) => fixturePeople.find((person) => person.login === name))
  if (github) Object.assign(boardPull, { requested_reviewers: selected, head: { sha: head, ref: headBranch }, base: { sha: base, ref: 'main' } })
  else Object.assign(boardIssue, { assignees: selected })
}
if (boardLabels) {
  if (github) Object.assign(boardIssue, { node_id: 'issue_board', labels: fixtureLabels.filter((label) => boardLabels.includes(label.name)) })
  else Object.assign(boardPull, { labels: boardLabels })
}
if (boardEdit) Object.assign(github ? boardIssue : boardPull, boardEdit)
const paginated = existsSync('.git/activity-multiple-pages')
const tooLarge = existsSync('.git/activity-large-diff')
const commentResource = github ? 'repos/acme/review-example/issues/comments/11' : `${request}/notes/11`
const replyResource = github ? 'repos/acme/review-example/pulls/comments/71' : `${request}/notes/71`
if (boardBranchUpdate && !github && command === 'api' && args.includes(host) && method === 'PUT' && endpoint === `${request}/rebase`) {
  const payload = JSON.parse(readFileSync(0, 'utf8'))
  appendFileSync(boardBranchUpdateLog, JSON.stringify(payload) + '\n')
  respond(202, { rebase_in_progress: true })
  process.exit()
}
if (boardLifecycle && command === 'api' && args.includes(host) && endpoint === request && method === (github ? 'PATCH' : 'PUT')) {
  const payload = JSON.parse(readFileSync(0, 'utf8'))
  const branch = github ? payload.base : payload.target_branch
  if (branch) {
    writeFileSync(boardLifecycleFile, JSON.stringify({ ...boardLifecycle, branch }))
    respond(200, { ...boardPull, base: { sha: base, ref: branch }, target_branch: branch })
    process.exit()
  }
}
if (boardMerge && command === 'api' && args.includes(host) && method === 'PUT' && endpoint === `${request}/merge`) {
  const payload = JSON.parse(readFileSync(0, 'utf8'))
  if (payload.sha !== head) {
    respond(409, {})
    process.exit(1)
  }
  appendFileSync(boardMergeLog, JSON.stringify(payload) + '\n')
  respond(200, github ? { merged: true } : { ...boardPull, state: 'merged' })
  process.exit()
}
if (boardPeople && github && command === 'api' && args.includes(host) && endpoint === `${request}/requested_reviewers` && ['POST', 'DELETE'].includes(method)) {
  const { reviewers } = JSON.parse(readFileSync(0, 'utf8'))
  if (method === 'POST' && existsSync('.git/reject-board-person-add')) {
    respond(422, {})
    process.exitCode = 1
  } else {
    const saved = method === 'POST' ? Array.from(new Set([...boardPeople, ...reviewers])) : boardPeople.filter((name) => !reviewers.includes(name))
    writeFileSync(boardPeopleFile, JSON.stringify(saved))
    respond(200, {})
  }
  process.exit()
}
if (existsSync(boardDiscussionFile) && command === 'api' && args.includes(host)) {
  const changed = boardDiscussionNotes.find((entry) => endpoint === (github ? `repos/acme/review-example/issues/comments/${entry.id}` : `${request}/notes/${entry.id}`))
  if (changed) {
    if (method === 'GET') process.stdout.write(JSON.stringify(changed))
    else if (method === 'DELETE') {
      writeFileSync(boardDiscussionFile, JSON.stringify(boardDiscussionNotes.filter((entry) => entry.id !== changed.id)))
      respond(204)
    } else if (method === (github ? 'PATCH' : 'PUT')) {
      changed.body = JSON.parse(readFileSync(0, 'utf8')).body
      changed.updated_at = date(8)
      writeFileSync(boardDiscussionFile, JSON.stringify(boardDiscussionNotes))
      respond(200, changed)
    } else process.exitCode = 1
    process.exit()
  }
  if (method === 'POST' && endpoint === boardDiscussionEndpoint) {
    if (existsSync('.git/reject-board-comment')) {
      respond(403, {})
      process.exitCode = 1
    } else {
      const body = JSON.parse(readFileSync(0, 'utf8')).body
      const id = Math.max(80, ...boardDiscussionNotes.map((entry) => entry.id + 1))
      const saved = { ...note(id, own, body, 7), issue_url: `https://api.github.com/${boardIssuePath}` }
      writeFileSync(boardDiscussionFile, JSON.stringify([...boardDiscussionNotes, saved]))
      respond(201, saved)
    }
    process.exit()
  }
}
if (boardEdit && command === 'api' && args.includes(host) && endpoint === (github ? boardIssuePath : request) && method === (github ? 'PATCH' : 'PUT')) {
  const body = JSON.parse(readFileSync(0, 'utf8'))
  Object.assign(boardEdit, body)
  if (body.state_event) boardEdit.state = body.state_event === 'close' ? 'closed' : 'opened'
  if (body.state === 'open') boardEdit.state_reason = 'reopened'
  writeFileSync(boardEditFile, JSON.stringify(boardEdit))
  respond(200, { ...(github ? boardIssue : boardPull), ...boardEdit })
  process.exit()
}
if (command === 'api' && args.includes(host) && endpoint === commentResource) {
  if (method === 'GET') process.stdout.write(JSON.stringify(ownNote()))
  else if (method === (github ? 'PATCH' : 'PUT')) {
    writeFileSync(ownerNoteFile, JSON.parse(readFileSync(0, 'utf8')).body)
    respond(200, ownNote())
  } else if (method === 'DELETE') {
    writeFileSync(ownerNoteFile, '')
    respond(204)
  } else process.exitCode = 1
  process.exit()
}
if (command === 'api' && args.includes(host) && endpoint === replyResource) {
  const item = JSON.parse(stored(replyFile) ?? 'null')
  const reply = () => github ? { ...inline(item), in_reply_to_id: 21 } : item
  if (!item) {
    respond(404, {})
    process.exitCode = 1
  } else if (method === 'GET') process.stdout.write(JSON.stringify(reply()))
  else if (method === (github ? 'PATCH' : 'PUT')) {
    item.body = JSON.parse(readFileSync(0, 'utf8')).body
    item.updated_at = date(7)
    writeFileSync(replyFile, JSON.stringify(item))
    respond(200, reply())
  } else if (method === 'DELETE') {
    writeFileSync(replyFile, 'null')
    respond(204)
  } else process.exitCode = 1
  process.exit()
}
if (command === 'api' && args.includes(host) && method === 'GET') {
  let result
  if (endpoint === 'user') result = own
  else if (boardPeople && endpoint.startsWith(github ? 'repos/acme/review-example/collaborators?' : 'projects/acme%2Fteam%2Freview-example/users?')) result = fixturePeople
  else if (endpoint.startsWith(github ? 'repos/acme/review-example/labels?' : 'projects/acme%2Fteam%2Freview-example/labels?')) result = fixtureLabels
  else if (github && endpoint.startsWith('search/issues?')) {
    const query = new URLSearchParams(endpoint.split('?')[1]).get('q')
    const entry = query.includes('is:pr') ? boardPull : boardIssue
    const search = /in:title "([^"]*)"/.exec(query)?.[1] ?? ''
    const state = /is:(open|closed|merged)\b/.exec(query)?.[1]
    const labels = [...query.matchAll(/label:"([^"]*)"/g)].map((match) => match[1])
    const candidates = boardGroup ? [...query.matchAll(/\brepo:(\S+)/g)].flatMap(([, repo]) =>
      boardGroup[repo] ? [{ ...entry, title: boardGroup[repo], repository_url: `https://api.github.com/repos/${repo}` }] : []) : [entry]
    if (entry === boardIssue && closedBoardIssue) candidates.push(closedBoardIssue)
    const author = /\bauthor:(\S+)/.exec(query)?.[1]
    const matched = candidates.filter((candidate) => (!state || candidate.state === state) && candidate.title.toLowerCase().includes(search.toLowerCase()) &&
      (!author || candidate.user.login === (author === '@me' ? own.login : author)) &&
      (candidate !== closedBoardIssue || !query.includes('assignee:@me')) &&
      labels.every((label) => candidate.labels.some((assigned) => assigned.name === label)))
    result = { total_count: matched.length, items: matched }
  }
  else if (!github && endpoint.startsWith('projects/acme%2Fteam%2Freview-example/merge_requests?')) {
    const labels = (new URLSearchParams(endpoint.split('?')[1]).get('labels') ?? '').split(',').filter(Boolean)
    result = labels.every((label) => boardPull.labels.includes(label)) ? [boardPull] : []
  }
  else if (!github && endpoint.startsWith('projects/acme%2Fteam%2Freview-example/issues?')) {
    const assignee = new URLSearchParams(endpoint.split('?')[1]).get('assignee_username')
    result = !assignee || boardIssue.assignees?.some((person) => person.username === assignee) ? [boardIssue] : []
  }
  else if (endpoint === boardIssuePath) result = boardIssue
  else if (closedBoardIssue && endpoint === `repos/${githubRepository}/issues/13`) result = closedBoardIssue
  else if (boardBranchUpdate && !github && endpoint === `${request}?include_rebase_in_progress=true`) {
    result = { ...boardPull, rebase_in_progress: existsSync(boardBranchUpdateLog) }
  }
  else if (boardLifecycle && endpoint === request && !args.includes('Accept: application/vnd.github.diff')) result = boardPull
  else if (boardLifecycle && endpoint.startsWith(github ? 'repos/acme/review-example/branches?' : 'projects/acme%2Fteam%2Freview-example/repository/branches?')) {
    result = ['main', 'previous', 'release/next'].map((name) => ({ name }))
  }
  else if (boardMerge && endpoint === request && !args.includes('Accept: application/vnd.github.diff')) result = boardPull
  else if (boardReferences && endpoint === linkedIssuePath) result = { ...boardIssue, number: 42, iid: 42, title: linkedIssueTitle }
  else if (boardReferences && endpoint.startsWith(`${linkedIssuePath}/${github ? 'timeline' : 'discussions'}?`)) result = []
  else if (!github && boardChecks && endpoint === request && !args.includes('Accept: application/vnd.github.diff')) {
    result = { ...boardPull, sha: head, head_pipeline: {
      id: 37, project_id: 92, sha: checksHead, ref: headBranch, status: 'failed', web_url: `${gitlabBoardPipelineURL}pipelines/37`,
    } }
  }
  else if (!github && boardChecks && endpoint === 'projects/92/pipelines/37/jobs?page=1&per_page=100') {
    result = [{ id: 1, name: 'build', status: 'success', web_url: `${gitlabBoardPipelineURL}jobs/1` },
      { id: 2, name: 'lint', status: 'failed', web_url: `${gitlabBoardPipelineURL}jobs/2` }]
  }
  else if (boardPeople && github && endpoint === request) result = boardPull
  else if ((boardEdit || boardLabels) && !github && endpoint === request) result = boardPull
  else if (endpoint.startsWith(`${boardIssuePath}/${github ? 'timeline' : 'discussions'}?`)) {
    const initial = { ...note(44, other, `Existing ${boardHostName} issue comment`, 4), issue_url: `https://api.github.com/${boardIssuePath}` }
    if (github) {
      result = [initial, ...boardDiscussionNotes]
      if (boardReferences) result.push(
        githubMention(42, linkedIssueTitle, 'acme/other/issues/42', 7),
        githubMention(17, title, 'acme/review-example/pull/17', 8, {}),
        githubMention(7, 'External issue', 'external/track/issues/7', 9),
      )
    } else {
      result = [{ id: discussionID, notes: [initial] }]
      if (boardReferences) result.push(
        ...['issue shared#42', 'merge request !17', 'issue external/track#7'].map((reference, index) => ({
          notes: [{ ...note(45 + index, other, `mentioned in ${reference}`, 7 + index), system: true }],
        })),
      )
    }
  }
  else if (github && endpoint === `${issue}/timeline${suffix}`) result = [
    ...listNotes(),
    { event: 'reviewed', id: 20, commit_id: head, state: 'approved', submitted_at: date(3), user: other },
    { event: 'committed', sha: head, message: 'Add hosted support', author: { name: 'Developer', date: date(1) } },
  ]
  else if (github && paginated && endpoint === `${issue}/timeline?per_page=30&page=2`) result = [note(35, other, 'An activity item on page two', 7)]
  else if (github && endpoint === `${request}/comments${suffix}`) result = threadNotes().map((entry) => entry.id === 21 ? inline(entry) : { ...inline(entry), in_reply_to_id: 21 })
  else if (github && paginated && endpoint === `${request}/comments?per_page=30&page=2`) result = []
  else if (github && endpoint === 'repos/acme/review-example/pulls/comments/21') result = inline(threadRoot)
  else if (github && endpoint === 'repos/acme/review-example/pulls/comments/22') result = { ...inline(earlierReply), in_reply_to_id: 21 }
  else if (!github && endpoint === `${request}/discussions${suffix}`) result = [
    ...[...listNotes(), ...boardDiscussionNotes, { ...note(19, other, 'approved this merge request', 3), system: true }].map((entry) => ({ notes: [entry] })),
    discussion(),
  ]
  else if (!github && endpoint === `${request}/discussions/${discussionID}`) result = discussion()
  else if (!github && endpoint === `${request}/commits${suffix}`) result = [{ id: head, title: 'Add hosted support', author_name: 'Developer', committed_date: date(1) }]
  if (result !== undefined) {
    if (github && paginated && endpoint === `${issue}/timeline${suffix}`) {
      while (result.length < 30) result.push({ event: 'labeled', id: 100 + result.length })
    }
    process.stdout.write(JSON.stringify(result))
    process.exit()
  }
}
if (command === 'api' && args.includes(host) && args.includes('POST') && args.includes('--include') && args.includes('--input')) {
  const body = JSON.parse(readFileSync(0, 'utf8'))
  if (boardGroup && github && endpoint === 'graphql' && body.query?.startsWith('query BoardGroup')) {
    const data = {}
    const errors = []
    for (const [, index, fields] of body.query.matchAll(/r(\d+): repository[^\n]+?\{ nameWithOwner([^\n]*)/g)) {
      const key = `r${index}`
      const nameWithOwner = `${body.variables[`owner${index}`]}/${body.variables[`name${index}`]}`
      const fixtureTitle = boardGroup[nameWithOwner]
      if (!fixtureTitle) {
        data[key] = null
        errors.push({ type: 'NOT_FOUND', path: [key], message: 'Could not resolve repository' })
        continue
      }
      data[key] = { nameWithOwner }
      if (fields.includes('item:')) {
        data[key].item = body.variables.number === 12 && fields.includes('item: issue')
          ? { number: 12, title: fixtureTitle, state: 'OPEN', updatedAt: date(2), author: { login: 'me' } } : null
      }
    }
    respond(200, { data, errors })
    process.exitCode = errors.length ? 1 : 0
  } else if (boardMergeQueue && github && endpoint === 'graphql' && body.query?.includes('query BoardMergeWatch')) {
    if (`${body.variables.owner}/${body.variables.name}` !== githubRepository || body.variables.number !== 17) {
      respond(422, {})
      process.exit(1)
    }
    respond(200, { data: { repository: { pullRequest: { number: 17, state: boardMergeQueue.merged ? 'MERGED' : 'OPEN',
      isInMergeQueue: Boolean(boardMergeQueue.entry), autoMergeRequest: boardMergeQueue.auto ?? null } } } })
    process.exit()
  }
  if (boardMergeQueue && github && endpoint === 'graphql') {
    const operation = {
      BoardEnqueue: 'enqueue', BoardDequeue: 'dequeue',
      BoardEnableAutoMerge: 'enable', BoardDisableAutoMerge: 'disable',
    }[/^mutation (\w+)/.exec(body.query ?? '')?.[1]]
    if (operation) {
      const input = body.variables.input
      if (input.expectedHeadOid && input.expectedHeadOid !== head) {
        respond(200, { errors: [{ type: 'UNPROCESSABLE', message: 'Head changed' }] })
        process.exit()
      }
      appendFileSync(boardMergeQueueLog, JSON.stringify({ action: operation, input }) + '\n')
      const entry = { id: 'QE_1', position: 3 }
      if (operation === 'enqueue') boardMergeQueue.entry = entry
      if (operation === 'dequeue') delete boardMergeQueue.entry
      if (operation === 'enable') boardMergeQueue.auto = { enabledAt: date(7) }
      if (operation === 'disable') delete boardMergeQueue.auto
      writeFileSync(boardMergeQueueFile, JSON.stringify(boardMergeQueue))
      const result = ['enqueue', 'dequeue'].includes(operation) ? { mergeQueueEntry: entry } : {
        pullRequest: { id: 'PR_17', state: 'OPEN', isInMergeQueue: Boolean(boardMergeQueue.entry), autoMergeRequest: boardMergeQueue.auto ?? null },
      }
      respond(200, { data: { result } })
      process.exit()
    }
  }
  if (boardBranchUpdate && github && endpoint === 'graphql' && body.query?.includes('mutation BoardBranchUpdate')) {
    const input = body.variables.input
    if (input.expectedHeadOid !== head) {
      respond(200, { errors: [{ type: 'UNPROCESSABLE', message: 'Head changed' }] })
      process.exit()
    }
    appendFileSync(boardBranchUpdateLog, JSON.stringify(input) + '\n')
    respond(200, { data: { updatePullRequestBranch: { pullRequest: { id: 'PR_17' } } } })
    process.exit()
  }
  if (boardLifecycle && endpoint === 'graphql' && body.query?.includes('mutation BoardDraft')) {
    const draft = github ? body.query.includes('convertPullRequestToDraft(') : body.variables.input.draft
    writeFileSync(boardLifecycleFile, JSON.stringify({ ...boardLifecycle, draft }))
    respond(200, { data: { result: {} } })
    process.exit()
  }
  if (github && endpoint === 'graphql' && body.query?.includes('query BoardChecks')) {
    const statusCheckRollup = boardChecks ? { state: 'FAILURE', contexts: { totalCount: 2, nodes: [
      { __typename: 'CheckRun', name: 'build', status: 'COMPLETED', conclusion: 'SUCCESS', detailsUrl: 'https://github.com/acme/review-example/actions/runs/1' },
      { __typename: 'StatusContext', context: 'lint', state: 'FAILURE', targetUrl: 'https://ci.example.com/lint' },
    ] } } : null
    respond(200, { data: { repository: { pullRequest: { commits: { nodes: [{ commit: { oid: checksHead, statusCheckRollup } }] } } } } })
    process.exit()
  }
  if (endpoint === 'graphql' && body.query?.includes('query BoardPermissions')) {
    const writable = !existsSync('.git/read-only-board')
    const allowed = Boolean(boardEdit || boardLifecycle) && writable
    const perms = { edit: allowed, close: allowed, reopen: allowed, labels: Boolean(boardLabels) && writable,
      assignees: Boolean(boardPeople) && writable, updateBranch: boardBranchUpdate && writable }
    if (boardMergeQueue) Object.assign(perms, { headRefOid: head, baseRefName: 'main', state: 'OPEN',
      isMergeQueueEnabled: boardMergeQueue.required, isInMergeQueue: Boolean(boardMergeQueue.entry),
      mergeQueueEntry: boardMergeQueue.entry ?? null, autoMergeRequest: boardMergeQueue.auto ?? null })
    respond(200, { data: { project: { viewerPermission: (boardPeople || boardMerge || boardLifecycle) && writable ? 'WRITE' : 'READ',
      mergeCommitAllowed: Boolean(boardMerge || boardLifecycle), squashMergeAllowed: boardMerge,
      autoMergeAllowed: Boolean(boardMergeQueue), item: github ? perms : { userPermissions: perms } } } })
    process.exit()
  }
  if (endpoint === 'graphql' && body.query?.includes('mutation BoardPeople') && boardPeople && !github) {
    const { add, remove } = body.variables
    const saved = Array.from(new Set([...boardPeople.filter((name) => !(remove?.assigneeUsernames ?? []).includes(name)), ...(add?.assigneeUsernames ?? [])]))
    writeFileSync(boardPeopleFile, JSON.stringify(saved))
    respond(200, { data: {} })
    process.exit()
  }
  if (endpoint === 'graphql' && body.query?.includes('mutation BoardLabels') && boardLabels) {
    const { add, remove } = body.variables
    const decodeLabels = (ids) => (ids ?? []).map((id) => fixtureLabels.find((label) => (github ? label.node_id : `gid://gitlab/Label/${label.id}`) === id)?.name)
    const additions = decodeLabels(add?.labelIds)
    const blockRemoval = existsSync('.git/reject-board-label-removal')
    const removals = blockRemoval ? [] : decodeLabels(remove?.labelIds)
    const saved = Array.from(new Set([...boardLabels.filter((label) => !removals.includes(label)), ...additions]))
    writeFileSync(boardLabelsFile, JSON.stringify(saved))
    respond(200, blockRemoval ? { errors: [{ message: 'The label could not be removed' }], data: { add: {} } } : { data: {} })
    process.exit()
  }
  appendFileSync('.git/hosted-publications', JSON.stringify({ endpoint, body }) + '\n')
  if (github && (endpoint === `${request}/reviews` || endpoint === `${issue}/comments`) && existsSync('.git/uncertain-publication')) {
    respond(502, {})
    process.exitCode = 1
  } else if (github && endpoint === `${request}/reviews` && body.commit_id === head) {
    respond(200, { id: 42, commit_id: body.commit_id, state: { COMMENT: 'COMMENTED', APPROVE: 'APPROVED', REQUEST_CHANGES: 'CHANGES_REQUESTED' }[body.event] })
  } else if (github && endpoint === `${issue}/comments`) {
    writeFileSync(publishedFile, body.body)
    respond(201, { id: 57 })
  } else if (endpoint === (github ? `${request}/comments/21/replies` : `${request}/discussions/${discussionID}/notes`)) {
    const item = note(71, own, body.body, 6)
    writeFileSync(replyFile, JSON.stringify(item))
    appendFileSync(replyLog, JSON.stringify({ endpoint, body }) + '\n')
    respond(201, github ? { ...inline(item), in_reply_to_id: 21 } : item)
  } else if (!github && endpoint === 'graphql' && body.query.includes('mergeRequestRequestChanges')) {
    respond(200, { data: { mergeRequestRequestChanges: { errors: [], mergeRequest: { iid: '17' } } } })
  } else if (!github && endpoint === `${request}/approve` && body.sha === head) {
    respond(201, { approved: true })
  } else if (!github && endpoint === `${request}/notes`) {
    if (existsSync('.git/reject-publication-comment')) {
      respond(403, {})
      process.exitCode = 1
    } else {
      writeFileSync(publishedFile, body.body)
      respond(201, { id: 57 })
    }
  } else {
    respond(422, {})
    process.exitCode = 1
  }
  process.exit()
}
if (command !== 'api' || !args.includes(host) || !args.includes('GET') || !endpoint?.startsWith(request)) {
  process.stderr.write('unexpected fixture Git-host request\n')
  process.exit(1)
}

const line = moved ? 'github updated remote change' : github ? 'github remote change' : 'gitlab remote change'
const patch = `diff --git a/remote.go b/remote.go\n--- a/remote.go\n+++ b/remote.go\n@@ -1 +1 @@\n-before\n+${line}\n`
if (github && args.includes('Accept: application/vnd.github.diff') || !github && endpoint === `${request}/raw_diffs`) {
  process.stdout.write(patch)
} else if (!github && endpoint === `${request}/diffs?per_page=65`) {
  process.stdout.write(JSON.stringify([{ old_path: 'remote.go', new_path: 'remote.go', too_large: false, collapsed: false }]))
} else if (endpoint === request) {
  process.stdout.write(JSON.stringify(github ? {
    number: 17, title, state: 'open', changed_files: tooLarge ? 65 : 1, head: { sha: head, ref: headBranch }, base: { sha: base, ref: 'main' },
  } : {
    iid: 17, title, state: 'opened', changes_count: tooLarge ? '65' : '1', source_branch: headBranch, target_branch: 'main',
    diff_refs: { base_sha: base, start_sha: base, head_sha: head },
  }))
} else {
  process.stderr.write('unexpected fixture Git-host endpoint\n')
  process.exit(1)
}
