# Run a public demo

This page shows how to let strangers try a real cloudipam server: the web UI,
the REST API, `ipamctl` and the read side of the OpenTofu and Crossplane
providers. It is for people who host such a server. To only show the web UI, the
[browser demo](../contributing/demo.md) needs no server.

**Everyone who can reach the server can read all of its networks.** Use a
separate server with made-up data, never one that holds real networks.

## Turn it on

1. Set these variables ([Configuration](../reference/configuration.md)), in the
   Helm chart with `extraEnv`:

   - `IPAM_DEMO=on`
   - `IPAM_BOOTSTRAP_ADMIN_PASSWORD`: a long random password. The normal sign-in
     form stays open.
   - `IPAM_TRUSTED_PROXIES`: the addresses of your reverse proxy. Without it all
     visitors count as one address and share its limits.

2. Restart the server, sign in as the admin and
   [import](import-and-export.md) sample networks.

The sign-in page now shows *Open the demo*.

## What visitors can do

They all share the account `demo@cloudipam.invalid`, which holds
`roles/ipam.viewer` at the root.

- **Read** everything a viewer can, in the UI and through the API.
- **Create API tokens** for `ipamctl` and the API under *Settings → API tokens*.
  A token lives one day at most. Visitors see and revoke only the tokens of
  their own session.
- **Nothing else.** The server refuses every other write with
  `403 DEMO_RESTRICTED`: networks, password, two-factor sign-in, dashboard. That
  holds even if someone grants the account more roles.

There is no password, so nobody can guess it, change it or lock the others out.
Each address may open 60 demo sessions in ten minutes.

## Before you publish the address

- A viewer can read access policies, with the names and emails of the people
  and groups in them. Do not grant roles to real people on this server; the
  bootstrap admin needs none.
- Demo sign-ins are audited without the visitor's address. The request log of
  the server, and of your proxy, still contains it.

## Turn it off

Set `IPAM_DEMO=off` and restart. The server disables the demo account, which
ends all sessions and tokens of its visitors at once.

## Next steps

- [Access model](../explanation/access-model.md)
- [Automate with tokens](automate-with-tokens.md)
