import { useCallback, useRef, useState, type ClipboardEvent, type DragEvent } from 'react'
import { attachOfficeFile, importWorkspaceImage, uploadImage } from '../../lib/api'
import { type InlineAttachment } from '../../lib/inline-attachments'
import { makeInlineTextFile, readInlineTextFile } from '../../lib/inline-text-files'
import { isOfficeFile, loadOfficeMode, type OfficeChoice } from '../../lib/inline-office-files'
import { describeError } from '../../stores/notices'
import { useDrafts, type DraftImage, type Upload, type UploadError } from '../../stores/drafts'

const none: never[] = []
let nextKey = 0

const lockedMessage = 'images go with the next message'
type DraftSelection = { from: number; to: number }
type PlaceAttachments = (selection?: DraftSelection) => (attachments: InlineAttachment[]) => void
type AttachmentJob = { name: string; file?: File; load: () => Promise<InlineAttachment> }

// useAttachments uploads images picked, pasted or dropped into the composer;
// the message is sent with their ids. What is attached to each session lives
// in the drafts store, so switching sessions keeps it. locked (a running turn
// only takes text) refuses pasted and dropped images as the Attach button does.
export function useAttachments(sessionId: string | undefined, locked = false, placeAttachments?: PlaceAttachments, localFiles = false) {
  const items: DraftImage[] = useDrafts((s) => (sessionId && s.images[sessionId]) || none)
  const uploads: Upload[] = useDrafts((s) => (sessionId && s.uploads[sessionId]) || none)
  const errors: UploadError[] = useDrafts((s) => (sessionId && s.errors[sessionId]) || none)
  const [dragging, setDragging] = useState(false)
  const [officeChoice, setOfficeChoice] = useState<{ names: string[]; apply: (mode: OfficeChoice) => void }>()
  // dragenter/dragleave fire for every child crossed; count to know when the
  // pointer really left.
  const depth = useRef(0)

  const attach = useCallback(async (jobs: AttachmentJob[], selection?: DraftSelection) => {
    if (!sessionId || !jobs.length) return
    const place = placeAttachments?.(selection)
    const drafts = useDrafts.getState()
    const queue = jobs.map((job) => {
      const key = `u${++nextKey}`
      drafts.startUpload(sessionId, key, job.name, job.file)
      return { ...job, key }
    })
    const uploaded: InlineAttachment[] = []
    for (const { key, load } of queue) {
      try {
        const attachment = await load()
        if (place) uploaded.push(attachment)
        else if (!('text' in attachment) && !('office' in attachment)) drafts.addImage(sessionId, attachment)
        drafts.finishUpload(sessionId, key)
      } catch (err) {
        drafts.failUpload(sessionId, key, describeError(err))
      }
    }
    place?.(uploaded)
  }, [sessionId, placeAttachments])

  const add = useCallback(
    async (files: Iterable<File>) => {
      if (!sessionId) return
      const batch = Array.from(files)
      const officeNames = localFiles ? batch.filter((file) => isOfficeFile(file.name)).map((file) => file.name) : []
      const load = async (mode: OfficeChoice) => {
        const drafts = useDrafts.getState()
        drafts.clearErrors(sessionId)
        const jobs: AttachmentJob[] = []
        for (const file of batch) {
          if (localFiles && isOfficeFile(file.name)) {
            jobs.push({ name: file.name, file, load: async () => {
              const response = await attachOfficeFile(sessionId, file, mode)
              return 'text' in response ? makeInlineTextFile(file.name, response.text) : { id: response.id, name: file.name, office: true }
            } })
          } else if (file.type.startsWith('image/')) {
            const name = file.name || 'Image'
            if (locked && localFiles) drafts.reject(sessionId, `u${++nextKey}`, name, 'The selected model cannot accept images.')
            else jobs.push({ name, file, load: async () => ({ ...await uploadImage(sessionId, file), name }) })
          } else if (localFiles) {
            jobs.push({ name: file.name, file, load: () => readInlineTextFile(file) })
          } else {
            drafts.reject(sessionId, `u${++nextKey}`, file.name, `only images can be attached: ${file.name}`)
          }
        }
        await attach(jobs)
      }
      const mode = officeNames.length ? loadOfficeMode() : 'text'
      if (mode === 'ask') {
        setOfficeChoice({ names: officeNames, apply: (choice) => { setOfficeChoice(undefined); void load(choice) } })
      } else {
        await load(mode)
      }
    },
    [sessionId, attach, locked, localFiles],
  )

  const addWorkspaceImage = async (path: string, selection: DraftSelection) => {
    if (!sessionId) return
    useDrafts.getState().clearErrors(sessionId)
    await attach([{ name: path, load: async () => ({ ...await importWorkspaceImage(sessionId, path), name: path }) }], selection)
  }

  // refuse says why pasted or dropped images were not taken.
  const refuse = () => {
    if (!sessionId) return
    useDrafts.getState().clearErrors(sessionId)
    useDrafts.getState().reject(sessionId, `u${++nextKey}`, 'images', lockedMessage)
  }

  const dropProps = {
    onPaste: (e: ClipboardEvent) => {
      if (!e.clipboardData?.files?.length) return
      // Text pasted alongside still goes into the box.
      if (locked && !localFiles) refuse()
      else void add(e.clipboardData.files)
    },
    onDragEnter: (e: DragEvent) => {
      if (!sessionId || (locked && !localFiles) || !hasFiles(e)) return
      depth.current++
      setDragging(true)
    },
    onDragLeave: () => {
      depth.current = Math.max(0, depth.current - 1)
      if (depth.current === 0) setDragging(false)
    },
    onDragOver: (e: DragEvent) => e.preventDefault(),
    onDrop: (e: DragEvent) => {
      depth.current = 0
      setDragging(false)
      if (!e.dataTransfer?.files?.length) return
      // Taken or not, a dropped file must not open in place of the app.
      e.preventDefault()
      if (locked && !localFiles) refuse()
      else void add(e.dataTransfer.files)
    },
  }

  return {
    sessionId,
    items,
    ids: items.map((a) => a.id),
    uploads,
    errors,
    uploading: uploads.length > 0,
    dragging,
    add,
    addWorkspaceImage,
    officeChoice,
    closeOfficeChoice: () => setOfficeChoice(undefined),
    remove: (id: string) => sessionId && useDrafts.getState().removeImage(sessionId, id),
    dismiss: (key: string) => sessionId && useDrafts.getState().dismissError(sessionId, key),
    // retry uploads a failed file again.
    retry: (key: string) => {
      const failed = errors.find((e) => e.key === key)
      if (!sessionId || !failed?.file) return
      useDrafts.getState().dismissError(sessionId, key)
      void add([failed.file])
    },
    clear: () => {
      if (!sessionId) return
      useDrafts.getState().clearImages(sessionId)
      useDrafts.getState().clearErrors(sessionId)
    },
    dropProps,
  }
}

function hasFiles(e: DragEvent): boolean {
  const types = e.dataTransfer?.types
  return !types || Array.from(types).includes('Files')
}
