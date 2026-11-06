// SPDX-License-Identifier: AGPL-3.0-or-later

package auth

// Embed the IANA time zone database so time zone names validate the same
// everywhere, without depending on the system's zoneinfo files.
import _ "time/tzdata"
