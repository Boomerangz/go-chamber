import { useEffect, useState } from 'react'
import { previewScheduledCron } from '../../lib/api'
import { describeError } from '../../stores/notices'

export default function ScheduledCronPreview({ name, cwd, cron, timezone }: {
  name: string
  cwd: string
  cron: string
  timezone: string
}) {
  const [preview, setPreview] = useState<{ key: string; runs: string[]; error: string }>()
  const expression = cron.trim()
  const zone = timezone.trim()
  const key = JSON.stringify([name, cwd, expression, zone])

  useEffect(() => {
    if (!expression || !zone) return
    const controller = new AbortController()
    const timer = setTimeout(() => {
      void previewScheduledCron({ name, cwd, cron: expression, timezone: zone }, controller.signal).then((runs) => {
        if (!controller.signal.aborted) setPreview({ key, runs, error: '' })
      }).catch((error: unknown) => {
        if (!controller.signal.aborted) setPreview({ key, runs: [], error: describeError(error) })
      })
    }, 220)
    return () => {
      clearTimeout(timer)
      controller.abort()
    }
  }, [name, cwd, expression, zone, key])

  if (preview?.key !== key) return null
  if (preview.error) return <p className="scheduled-cron-preview" role="status">{preview.error}</p>

  const format = makeFormatter(zone)
  return <div className="scheduled-cron-preview">
    <span>Upcoming runs</span>
    <ul aria-label="Upcoming runs">
      {preview.runs.map((run) => <li key={run}><time dateTime={run}>{format.format(new Date(run))}</time></li>)}
    </ul>
  </div>
}

function makeFormatter(zone: string): Intl.DateTimeFormat {
  const options: Intl.DateTimeFormatOptions = {
    year: 'numeric', month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit', second: '2-digit', timeZoneName: 'short',
  }
  try {
    return new Intl.DateTimeFormat(undefined, { ...options, timeZone: zone })
  } catch {
    return new Intl.DateTimeFormat(undefined, { ...options, timeZone: 'UTC' })
  }
}
