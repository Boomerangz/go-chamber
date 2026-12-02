import type { KeyboardEvent } from 'react'

// Native radio behaviour for the app's button groups, including missing CLIs.
export function radioKey(event: KeyboardEvent<HTMLDivElement>) {
  if (event.altKey || event.ctrlKey || event.metaKey || event.shiftKey) return
  const radios = [...event.currentTarget.querySelectorAll<HTMLButtonElement>('[role="radio"]:not(:disabled)')]
  const at = radios.indexOf(event.target as HTMLButtonElement)
  if (at < 0) return
  let next: number
  if (event.key === 'ArrowRight' || event.key === 'ArrowDown') next = (at + 1) % radios.length
  else if (event.key === 'ArrowLeft' || event.key === 'ArrowUp') next = (at - 1 + radios.length) % radios.length
  else if (event.key === 'Home') next = 0
  else if (event.key === 'End') next = radios.length - 1
  else return
  event.preventDefault()
  radios[next]!.focus()
  radios[next]!.click()
}
