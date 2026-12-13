export function askAssistant(text: string) {
  window.dispatchEvent(new CustomEvent('nexus:assistant-draft', { detail: text }))
}
