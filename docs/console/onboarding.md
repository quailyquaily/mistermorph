# Onboarding

Onboarding is the path from a fresh install to a working Console: where the app connects, logging
in, and Setup. Each app starts it differently. The desktop app asks where to connect, the phone app
asks for a server, and the web Console goes straight to login.

"Remote" means a remote Console server, reached by its address directly or through a relay. The
phone app has no local Console of its own, so this is the one model that works the same on the
desktop and the phone.

Onboarding adds one page, **Remote server**, shared by the desktop and phone apps. The login page
goes back to only logging in.

Status: built, except the relay section of the Remote server page (see "Reaching a Morph behind
NAT").

## Where each app starts

| App     | First screen                                        | Local Console          | Remote server page              |
| ------- | --------------------------------------------------- | ---------------------- | ------------------------------- |
| Desktop | Connection choice: This computer or Remote server   | Yes, the local core    | After choosing Remote server    |
| Phone   | Remote server page, when no server is saved         | No                     | Its first screen                |
| Web     | Login                                               | Served by one server   | Never                           |

## Desktop

The connection choice opens only on a first launch: no remote server saved, no choice saved, and no
local core installed (`desktop/nsh/src/connection.rs`, `needs_choice`).

```text
                         Connection choice
                  ( This computer | Remote server )
                     |                       |
               This computer           Remote server
                     |                       |
                     v                       v
            local core starts         address saved? ---- yes ----+
            automatic login                  |                    |
                     |                       no                   |
                     |                       v                    |
                     |              Remote server page            |
                     |              address, relay (optional)     |
                     |                       |                    |
                     |                     Next                   |
                     |                       v                    |
                     |                     Login <----------------+
                     |                       |
                     v                       v
              setup finished?         setup finished?
               |          |            |          |
               no        yes           no        yes
               v          |            v          |
             Setup        |          Setup        |
               |          |            |          |
               v          v            v          v
                 Console                 Console
```

- **This computer:** the local core logs in by itself, since the local Console has no password. The
  login page shows only when a password is set.
- **Remote server:** a saved address skips the Remote server page and goes to login.
- Setup saves to the Console server, so it always comes after login, never instead of it.

## Phone

The phone app has no local core, so there is no choice. Without a saved server it opens on the
Remote server page.

```text
        address saved?
         |          |
         no        yes
         v          |
   Remote server    |
   page             |
   address, QR,     |
   relay (opt.)     |
         |          |
       Next         |
         v          v
           Login
             |
      setup finished?
       |          |
       no        yes
       v          |
     Setup        |
       |          |
       v          v
         Console
```

## Web

The web Console is served by the Console server it talks to, so there is nothing to choose.
Endpoints are added later in Settings.

```text
   Login ---> setup finished? --- no ---> Setup ---> Console
                     |                                  ^
                    yes                                 |
                     +----------------------------------+
```

## Pages

| Page              | Route                | File                                    | Change                                  |
| ----------------- | -------------------- | --------------------------------------- | --------------------------------------- |
| Connection choice | `/connection-choice` | `pages/login/ConnectionChoicePage.tsx`  | Remote server goes to the new page      |
| Remote server     | `/connection-remote` | `pages/login/RemoteServerPage.tsx`      | New, desktop and phone                  |
| Login             | `/login`             | `pages/login/LoginPage.tsx`             | Only logs in                            |
| Setup             | `/e/<ref>/setup/...` | `pages/setup/SetupPage.tsx`             | Previous on the first step              |

Files are under `web/console-nsh/`.

### Remote server

- The same frame as the connection choice: a title, what to enter, the address field, then Next.
- The address field and, on the phone, the QR scan, an icon button inside the field's end, are the
  server dialog's (`pages/login/serverEntry.tsx`, shared with `ServerDialog.tsx`).
- **Next** checks the server (`GET /api/auth/config`), saves the address and goes to login. A failed
  check says why under the field and saves nothing.
- **Back**, on the desktop, goes to the connection choice: the outlined round button in the page's
  top left corner. The phone app has no Back: there is nowhere to go back to.
- `?server=<address>` fills the field (Setup's Previous). Without it the field starts from the saved
  address, or from the server last connected to: that address is kept when the app goes back to
  its local core or chooses where to connect again, and the login page's server dialog starts from
  it too. It is only what the field starts from; nothing connects until Next.
- Only the phone app, and the desktop app while it chooses where to connect, open it. Anywhere else
  the address opens the app as `/` does.

### Login

- Loses the server dialog that opens by itself on a first launch, and the Back to the choice
  (`login-connection-back`).
- Keeps its server row, which opens the server dialog to change servers later.

### Setup

Previous on the first step, in the desktop app, when Setup is not opened again from Settings, a
repair or an edit from the last page:

- On the local core: back to the connection choice. The local core keeps running.
- On a remote server: back to the Remote server page, the address filled in.

## Preview

The pages open in any Console, the web one included, at these addresses, each listed at `/__debug`.
They never redirect, start nothing and save nothing.

| Address                           | Shows                                              |
| --------------------------------- | -------------------------------------------------- |
| `/__onboarding_route_choice`      | The connection choice                              |
| `/__onboarding_route_remote`      | Remote server as the desktop app shows it: Back    |
| `/__onboarding_route_remote_phone`| Remote server as the phone app shows it: QR scan   |

- On the choice, Remote server goes to the Remote server preview, and This computer to `/`, where
  the Console it runs in stands in for a started local core.
- On Remote server, Next checks the address and opens the login page of the Console it runs in
  (`/login?stay`). In a browser another origin passes the check only where its server allows it
  (CORS); this Console's own address always does.

## Back

| From                               | Desktop                   | Phone                          |
| ---------------------------------- | ------------------------- | ------------------------------ |
| Remote server page                 | Connection choice         | None                           |
| Setup's first step, local core     | Connection choice         | Not reached                    |
| Setup's first step, remote server  | Remote server page        | Remote server page             |

## Reaching a Morph behind NAT

Today the relay forwards only a Morph's runtime API, at `<relay>/e/<endpoint_id>/runtime`
(`server.relay` in `assets/config/config.example.yaml`). The desktop and phone apps log in to a
Console server's API (`/api/...`, and the WebSocket the chat uses), which the relay does not
forward.

So the relay section of the Remote server page needs backend work first:

1. The relay forwards a Console server's API and its WebSocket, beside `/runtime`.
2. `console serve` registers with the relay as the runtime does (`server.relay`).
3. The app saves the relay address of that Console as its server address, and logs in there with the
   Console's password as it would directly.

Until then the Remote server page asks for the address alone.

## Where it lives

- `lib/platform.ts`: `awaitingConnectionChoice` (the desktop app is choosing), `reopenConnectionChoice`
  (Setup's Previous forgets the remote server and reopens the choice).
- `pages/login/LoginPage.tsx`: with no server to log in to, it sends the app to the Remote server
  page.
- `pages/setup/setup-state.ts`: `previousIsConnection` and `goPrevious`.
- Tests: `tests/desktop-first-launch-connection.test.tsx` (desktop), `tests/login-server.test.tsx`
  (phone).

## Open questions

- The relay section: is it the relay URL and the endpoint ID, and is the saved address
  `<relay>/e/<endpoint_id>`?
- The phone app after a logout: the login page's server row stays the only way to change the
  server. Should it open the Remote server page instead of the dialog?
