/**
 * visibleInterval repeats a request every ms while the tab is on screen, and at once on return
 * when a turn was missed. It returns a function that stops it.
 */
export function visibleInterval(run: () => unknown, ms: number): () => void {
  let missed = false
  const timer = setInterval(() => {
    if (document.hidden) missed = true
    else void run()
  }, ms)
  const onVisible = () => {
    if (document.hidden || !missed) return
    missed = false
    void run()
  }
  document.addEventListener('visibilitychange', onVisible)
  return () => {
    clearInterval(timer)
    document.removeEventListener('visibilitychange', onVisible)
  }
}
