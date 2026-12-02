# Running a relay for Chirp's network

This page is for people who run a Chirp relay and would like it to be part of
Chirp's default network. How to run a relay at all is in [`relay.md`](relay.md);
the design behind the network is in
[`status-page-proposal.md`](status-page-proposal.md).

## What the network is

When a Chirp is given no `-relay`, it uses a default network. The project
keeps the list of that network's servers and does not publish it: the list is
not in this repository, and the status page shows each server under a code
name, with its state and uptime, and nothing else about it.

Anyone can run a relay of their own and point a Chirp at it with `-relay` (or
`CHIRP_RELAY`). That needs no list and no permission, and nothing on this page
applies to it.

> [!IMPORTANT]
> **The network is not taking on servers** until its design is approved as a
> whole. Its rules are still being decided (the proposal's *Open questions*),
> and a relay should not join rules that may change under it.

## How to get in touch

Write to the project's private channel, [`SECURITY.md`](../SECURITY.md) names
it, rather than to a public issue. Say that you run a relay and would like to
talk about it. Do not put a Chirp code or link, a password, a token or a TURN
credential in the message.

A maintainer replies, asks what it needs to, and probes the relay once by
hand. Nothing about your relay is published in this repository, on the status
page or anywhere else the project runs.

## What a relay needs

- **HTTPS on a domain name**: not an IP address, not plain HTTP, and nothing
  after the host. The certificate must be valid.
- **`GET /healthz` answers `200` within 5 seconds** from the internet. That is
  the probe: nothing else about the relay is counted.
- Every item of the **security checklist** in [`relay.md`](relay.md), above
  all: only your proxy can reach the relay, and no log records request URIs.
- **Public mode** (`-mode public`, [`relay.md`](relay.md), *Public mode*), with
  its node key kept and backed up. It makes the relay a blind node: it only
  looks up how a Chirp can be reached over Nostr, and relays no session, so it
  never sees the last four digits of a code or the signalling. Neither mode
  sees the screen or the input: those go end to end, encrypted, between the
  two Chirps.
- **`-security-contact` set**, so that whoever finds a problem with the relay
  knows where to report it.
- **Kept up to date** with Chirp's releases.

### What you agree to

Some things cannot be checked from outside. By running a relay for the
network, you agree to:

- log no request URIs, routing digits or link tokens (the shipped Caddyfile's
  filtered logs, kept as they are);
- keep no record of lookups: who tried a code or a link, when, or whether it
  worked, and no client addresses in any log, the proxy's included (the
  shipped Caddyfile drops them too);
- run no analytics on the relay's users;
- not restrict access by country;
- publish, under the AGPL, any change you make to the relay's code.

## Once you are in

- **The relay is measured** every 30 seconds from outside, and its figures
  appear on the status page under its code name.
- **If something goes wrong** with it, the maintainer writes to you through
  the channel you used. A relay that stays non-conforming past its grace
  period is suspended.

## Leaving

Write to the same channel. The relay leaves the list, and its past figures
are not republished.

---

`SPDX-License-Identifier: AGPL-3.0-only`
