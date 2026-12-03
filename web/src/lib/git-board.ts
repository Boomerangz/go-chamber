import type { GitBoardRepositories, HostedRepository } from './api'

export const ALL_REPOSITORIES = 'all'

export function repositoryKey(repo?: HostedRepository): string {
  return repo?.checkout ? `${repo.url}|${repo.checkout}` : repo?.url ?? ''
}

export function repositoryLabel(repo: HostedRepository): string {
  return `${repo.repository} · ${repo.host}${repo.checkout ? ` · ${repo.checkout}` : ''}`
}

export function offersAllRepositories(catalog?: Pick<GitBoardRepositories, 'gitRoot' | 'repositories' | 'excluded'>): boolean {
  if (catalog?.gitRoot !== false) return false
  const checkouts = new Set([
    ...catalog.repositories.map((repo) => repo.checkout),
    ...(catalog.excluded ?? []).map(({ repository }) => repository.checkout),
  ])
  return checkouts.size > 1 && catalog.repositories.some((repo) => repo.host === 'github.com')
}
