// SPDX-License-Identifier: AGPL-3.0-or-later
//
// Small wrapper around fetch for keepledger's JSON API.
import { useEffect, useState } from 'react'

export class ApiError extends Error {
  constructor(status, message) {
    super(message)
    this.status = status
  }
}

// Fired when the server says we're not logged in (session expired), so the
// app can show the login screen.
export const UNAUTHORIZED_EVENT = 'keepledger:unauthorized'

export async function api(method, path, body) {
  const opts = { method, credentials: 'same-origin', headers: {} }
  if (method !== 'GET') {
    // The server only accepts JSON for changes (blocks cross-site forms).
    opts.headers['Content-Type'] = 'application/json'
    opts.body = JSON.stringify(body ?? {})
  }
  const res = await fetch(path, opts)
  let data = null
  try {
    data = await res.json()
  } catch {
    // Empty or non-JSON body.
  }
  if (!res.ok) {
    if (res.status === 401 && path !== '/api/login') {
      window.dispatchEvent(new Event(UNAUTHORIZED_EVENT))
    }
    throw new ApiError(res.status, data?.error ?? `HTTP ${res.status}`)
  }
  return data
}

export const get = (path) => api('GET', path)
export const post = (path, body) => api('POST', path, body)
export const put = (path, body) => api('PUT', path, body)
export const del = (path) => api('DELETE', path)

// useGet loads path (skipped while it is empty) and returns { data, error }.
// A response that arrives after path has changed is ignored, so a slow,
// older request can't replace a newer one. On an error the last data stays.
export function useGet(path) {
  const [state, setState] = useState({ data: null, error: null })
  useEffect(() => {
    if (!path) return
    let current = true
    get(path)
      .then((data) => current && setState({ data, error: null }))
      .catch((err) => current && setState((s) => ({ data: s.data, error: err.message })))
    return () => {
      current = false
    }
  }, [path])
  return state
}
