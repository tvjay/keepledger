// SPDX-License-Identifier: AGPL-3.0-or-later

// navigate("account/3") goes to #/account/3.
export function navigate(path) {
  window.location.hash = `#/${path}`
}
