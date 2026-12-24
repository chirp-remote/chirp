# How two Chirps find each other

The endpoints `signalling.Server` serves, and the messages two Chirps exchange
before a session starts. [product-model.md](product-model.md) says why it works
this way.

## The relay path

Codes, links and the throttle come from remotekit's `rendezvous`.

**The flow, as the server implements it:**

1. A Chirp starts: `POST /api/peers {name}` → `peer_id`, `code`,
   `formatted_code`, `link`. The `peer_id` is its credential and is returned
   only to it. It opens its owner socket, `GET /ws?role=owner&peer=ID`, and
   keeps it for as long as it runs. `GET /api/peers/{peer}` returns the code to
   show now (the start code is single-use and replaced once used or expired);
   `DELETE /api/peers/{peer}` on exit releases its codes and link and ends its
   session. A Chirp that exits without `DELETE` is released the same way by
   the reaper once its owner socket has been closed (or never opened) for
   `DefaultPeerGrace` (barahn/chirp#37).
2. Another Chirp types the code: `POST /api/redeem {code, name}` → session, or
   uses the link: `POST /api/links/{token}/sessions {name}` mints a single-use
   code and redeems it in one step. Both are metered per origin from one
   budget; unknown, expired and malformed codes are all `404`, throttled `429`,
   owner busy `409`. It joins with `GET /ws?role=controller&session=ID`.
3. When both ends are in the hub — whichever arrives second — the session moves
   `pending → connected → consent_requested` and the owner's socket receives
   `chirp.consent_request`, carrying remotekit's `bark.ConsentRequestPayload`
   (its `technician_name` is the controller's typed name) and
   `name_verified: false`.
4. The owner answers `POST /api/peers/{peer}/consent` with a
   `bark.ConsentResponsePayload`. It applies only to that peer's current
   session, only if `session_id` matches, and only in `consent_requested`.

**Deviation from the plan, deliberately:** the consent answer goes over HTTP,
authenticated by the peer ID, not up the owner's socket. The relay forwards
what a peer sends without parsing it, and answering on the socket would make
it parse the owner's messages. `TestConsentFlowEndToEnd` drives the whole flow
over HTTP and WebSocket only.

## The lookup

The same server also offers the **lookup** that decision 5 in
`docs/product-model.md` reduces the public server to. It sits on the same
`SessionManager`, so codes, links, the throttle, the registration cap and the
peer grace are the same code, not copies.

1. The owner registers as in [The relay path](#the-relay-path), step 1, then says how it can be reached
   over Nostr: `PUT /api/peers/{peer}/contact {key, relays}`. `key` is its
   per-session Nostr public key (64 lowercase hex), `relays` 1 to 8
   `ws://`/`wss://` URLs; anything else is `400`. It sends a new contact
   whenever it makes a new session key. It keeps its owner socket open, but
   only so the server knows it is running (decision 1, the peer grace): the
   lookup relays nothing over it.
2. The controller sends the code's routing part: `POST /api/lookup {code}`, or
   uses the link: `POST /api/links/{token}/lookup`. Either returns `{key,
   relays}` and nothing else. The code is spent exactly as `Redeem` spends it
   (a start code is replaced, a minted one is gone), and failures are metered
   from **the same per-origin budget** as `Redeem`, so the lookup is no cheaper
   way to sweep codes. No session is opened and the owner is not marked busy.
   An owner that set no contact answers `409`.
3. From there the two Chirps meet over Nostr (barahn/chirp#43) and bind each
   other with the PAKE over the code's secret part (barahn/chirp#21). The
   server never sees either.

`TestLookupFindsTheOwnerByCodeAndByLink` asserts that a lookup, by code and by
link, sends nothing to the owner's socket. The server only ever sees the six
routing digits; the four secret ones are the owner's Chirp's own ([The PAKE](#the-pake)).

**Known limits:**

- **One controller per owner at a time.** Deliberate for now.
- **A peer away from its owner socket past the grace period is released**
  (maintainer decision, `DefaultPeerGrace`, tunable with `SetPeerGrace`;
  barahn/chirp#37). `serveOwner` reports the socket opening and closing
  (`OwnerAttached`, `OwnerDetached`), and the reaper, every 10 s, releases a
  peer detached past the grace: codes, link and session, as `DELETE` does. It
  checks and removes under one `sm.mu`, so a peer attaching meanwhile is never
  released while attached; one released meanwhile gets its socket closed. A
  link therefore stops working at most grace + 10 s after its Chirp vanishes
  (decision 1). `Reap` runs a pass on demand.
- **Open sessions and registered peers are capped per controller origin**
  (maintainer decision, `DefaultMaxSessionsPerOrigin` and
  `DefaultMaxPeersPerOrigin`, tunable with `SetMaxSessionsPerOrigin` and
  `SetMaxPeersPerOrigin`; barahn/chirp#14). A session counts until it ends, is
  denied, or its undecided deadline passes; a refused redemption leaves the
  owner's code usable. The caps count live codes, not registrations. Behind
  `Server.ClientIP` the same caveat as the throttle applies: a NAT shares
  them.
- Controller identity is self-asserted by design (`docs/product-model.md`).

## Signalling over Nostr

With `Client.Nostr` set, Chirp shifts signalling from the server to public Nostr
relays. `cmd/chirp` sets it from `-nostr` or `CHIRP_NOSTR`, a comma-separated
list of Nostr relay URLs. Given neither and no relay of its own, it uses the
default server with a built-in list (`withDefaults`, `cmd/chirp/defaults.go`).
Releases up to `v0.6.0-rc.1` have no such list and take the relay path unless
`-nostr` is given.

1. **Owner (`nostrOwner`):** When registered, the owner listens on the
   configured Nostr relays under a key generated for that registration
   (`nostr.Listen` from remotekit's `signal/nostr`). It registers this contact
   (`key` and `relays`) with the server via `PUT /api/peers/{peer}/contact`. An
   initial code is held back (`awaitListening`, up to 10s) until the contact is
   registered, so an immediate lookup does not find an empty contact. If all
   relays disconnect, it listens under a new key and updates the contact.
2. **Controller (`helpOverNostr`):** When helping via code or link, the
   controller queries the server's lookup (`POST /api/lookup` or
   `POST /api/links/{token}/lookup`) to retrieve the contact, then dials the
   owner directly on Nostr via `nostr.Dial`.
3. **Knock protocol:** Before remotekit handles the WebRTC session, the two
   Chirps exchange out-of-band dotted messages:
   - `TypeAskConsent` (`consent.request`): Controller asks to connect with its
     asserted name.
   - `TypeConsentAnswer` (`consent.answer`): Owner answers (granted, declined,
     busy, or expired).
   - `TypeSessionEnd` (`session.end`) / `typeClose` (`close`): Session
     termination and controller disconnect.
4. **Data channel enforcement:** Because Nostr payloads must fit NIP-59 gift
   wraps and public relays should not carry bulk traffic even encrypted,
   sessions signalled over Nostr keep input, clipboard and files strictly on
   WebRTC data channels (`RequireDataChannel(true)` on `stream.Runner`), and
   `DisableRelayFallback(true)` stays on.
5. **Relay visibility:** Relays see only NIP-59 gift wraps (kind 1059)
   encrypted to ephemeral keys via NIP-44 v2. The server performs only code
   registration and lookup, seeing no session signalling.
6. **Coexistence:** An owner listening on Nostr can still be helped through the
   traditional server relay by a client without Nostr configured.

**Known limits:**

- **The ends are bound by the PAKE** ([The PAKE](#the-pake)): a key the lookup returns that
  is not the owner's fails the PAKE, so the lookup is no longer trusted.
- **`signal/nostr` is tagged.** Chirp pins `signal/nostr/v0.1.0`, the
  module's first release, which requires remotekit `v0.6.0`, and remotekit
  `v0.6.1`, the first release with `pake`.
- **Relays are not redialled** (barahn/remotekit#70): when every relay drops,
  the owner listens again under a new key and registers it, and a session in
  progress ends. **NIP-42 auth** (barahn/remotekit#71) is not supported, so
  relays that require it cannot be used.
- **The default list is only for the default server.** With `-relay`, `-nostr`
  must be given.
- **The key lives for a registration**, not for one session: it changes with
  every new code asked for (and after a session, which asks for one), and
  when the relays drop.
- A request over Nostr is open for **2 minutes** (`nostrAskFor`), then the
  prompt declines by itself.

## The PAKE

Over Nostr, the code is **6 + 4 digits**, `482-913-5071` (decision 5). The six
route: the server sees them. The four are made by the owner's Chirp
(`secretBook`, `client/pake.go`) and never leave the two people: they are the
password of a PAKE, remotekit's `pake` — CPace, draft-irtf-cfrg-cpace-21,
from [`mendsec/cpace`](https://github.com/mendsec/cpace) — whose review is in
barahn/remotekit#96. The link carries its own four after a dot
(`<token>.0042`), and the site's link page accepts that form.

1. **Before anyone is asked,** the controller sends `pake.start`, naming the
   routing part it used (or the link). The owner answers `pake.reply` under
   that code's secret, which it then forgets: **one attempt per code**. The
   controller checks the owner's proof, sends `pake.confirm`, and only then
   `consent.request`; the owner checks the controller's proof before it shows
   any prompt.
2. **Each end comes out with the other's ed25519 key**, proved by the code.
   The session is signed with them: the owner's runner signs its answers and
   acts only on offers the controller signed (`RequireSignedViewers`); the
   controller's viewer accepts answers only from the owner's key
   (`AgentKey`). The CPace inputs are the secret, a context naming the code or
   link, and the two Nostr keys of the attempt as the session ID.
3. **A failure shows at both ends** (docs/ux.md, Messages): the controller's
   window says the last four digits don't match, and the owner's says the
   same as it shows the code that replaced the spent one.
4. **Guessing is bounded.** A code is spent by the lookup and its secret by
   one PAKE, so each guess costs a code. The link mints codes, so the owner
   also gives a link up, with its code, after a few failed or abandoned PAKEs
   through it (`maxLinkFailures`); a PAKE left unconfirmed for `nostrPakeFor`
   counts as failed.
5. **The relay path is unchanged:** it has no PAKE and no signed viewers, so
   the relay is trusted with the session (`docs/product-model.md`). A Chirp
   that does not signal over Nostr, given a ten-digit code, uses its six routing
   digits.

**Known limits:** remotekit is pinned at the merge of barahn/remotekit#107
(a pseudo-version past `v0.6.0`, which predates `pake`) until the next
remotekit release; the owner's signing key lives for a registration, as its
Nostr key does; and an owner without Nostr shows six
digits, which a helper with Nostr cannot use (it says the code is
incomplete, before spending anything).

---

`SPDX-License-Identifier: AGPL-3.0-only`
Copyright (C) 2026 Fabrintek Engenharia Digital Ltda
