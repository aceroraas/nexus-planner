import { createRoot } from 'react-dom/client'
import { FloatingAssistant } from './components/FloatingAssistant'
import type { PageContext } from './types'

declare global {
  interface Window {
    documentPictureInPicture?: {
      requestWindow(options?: { width?: number; height?: number }): Promise<Window>
    }
  }
}

export async function openFloatingAssistant(getPageContext?: () => Promise<PageContext>) {
  const pip = window.documentPictureInPicture
  if (!pip) {
    throw new Error('Este navegador no soporta la ventana flotante. Usá Chrome o Edge.')
  }
  const win = await pip.requestWindow({ width: 420, height: 680 })
  win.document.title = 'Nexus · Asistente'

  const base = win.document.createElement('base')
  base.href = window.location.origin + '/'
  win.document.head.appendChild(base)

  for (const node of document.querySelectorAll('link[rel="stylesheet"], style')) {
    win.document.head.appendChild(node.cloneNode(true))
  }

  win.document.body.innerHTML = ''
  const root = win.document.createElement('div')
  root.id = 'floating-root'
  win.document.body.appendChild(root)
  const reactRoot = createRoot(root)
  reactRoot.render(<FloatingAssistant getPageContext={getPageContext} />)
  win.addEventListener('pagehide', () => reactRoot.unmount(), { once: true })
}
