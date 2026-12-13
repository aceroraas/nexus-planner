import React from 'react'
import ReactDOM from 'react-dom/client'
import { createBrowserRouter, RouterProvider } from 'react-router-dom'
import { App } from './App'
import { FloatingAssistant } from './components/FloatingAssistant'
import { resolvePageContext } from './pageContext'
import './styles.css'

// A data router is needed for useBlocker (unsaved plan guard). App keeps its
// own <Routes> so every path is still matched by the same shell.
const router = createBrowserRouter([{ path: '*', element: <App /> }])

ReactDOM.createRoot(document.getElementById('root')!).render(
  <React.StrictMode>
    {window.location.pathname === '/floating' ? (
      <FloatingAssistant getPageContext={() => resolvePageContext('/floating')} />
    ) : (
      <RouterProvider router={router} />
    )}
  </React.StrictMode>,
)
