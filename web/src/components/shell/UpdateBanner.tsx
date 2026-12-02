import { useSessionStore } from '../../stores/session'
import { useDrafts } from '../../stores/drafts'

export default function UpdateBanner() {
  const available = useSessionStore((s) => s.updateAvailable)
  const attachments = useDrafts((s) => Object.keys(s.images).length > 0 || Object.keys(s.uploads).length > 0 || Object.keys(s.errors).length > 0)
  if (!available) return null
  return (
    <div className="banner update-banner" role="status" aria-label="Update available">
      <span>A new version of go-chamber is available. Reload this page to update.</span>
      {attachments && <span>Unsent image attachments will be cleared.</span>}
      <span className="banner-actions">
        <button type="button" className="btn" onClick={() => window.location.reload()}>Reload page</button>
      </span>
    </div>
  )
}
