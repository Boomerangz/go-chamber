import { useState } from 'react'
import { cancelNativeJob, type NativeJob } from '../../lib/api'
import { describeError } from '../../stores/notices'

export function NativeJobsStrip({ sessionId, jobs }: { sessionId: string; jobs?: NativeJob[] }) {
  const [cancelling, setCancelling] = useState<string>('')
  const [error, setError] = useState('')
  if (!jobs || jobs.length === 0) return null

  const active = jobs.filter((j) => j.status === 'running' || j.status === 'stopping')
  const visible = active.length > 0 ? active : jobs.slice(-3)

  const cancel = async (jobId: string) => {
    setCancelling(jobId)
    setError('')
    try {
      await cancelNativeJob(sessionId, jobId)
    } catch (err) {
      setError(describeError(err))
    } finally {
      setCancelling('')
    }
  }

  return (
    <section className="native-jobs-strip" aria-label="Background jobs">
      <ul className="native-jobs-list">
        {visible.map((job) => (
          <li key={job.id} className="native-job-item">
            <span className="native-job-status">{job.status}</span>
            <code className="native-job-label">{job.label}</code>
            {(job.outputBytes ?? 0) > 0 && <small>{job.outputBytes} B</small>}
            {(job.status === 'running' || job.status === 'stopping') && (
              <button
                type="button"
                className="btn btn-xs"
                disabled={cancelling === job.id || job.status === 'stopping'}
                onClick={() => void cancel(job.id)}
              >
                Cancel
              </button>
            )}
          </li>
        ))}
      </ul>
      {error && <p role="alert">{error}</p>}
    </section>
  )
}
