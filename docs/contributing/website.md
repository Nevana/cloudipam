# Publish the website

`site/` is served at <https://cloudipam.dev> by the Cloudflare Worker
`cloudipam-site`, as static files without Worker code. `site/wrangler.jsonc`
holds the configuration.

## Deploy by hand

With access to the Cloudflare account:

```bash
cd site
npx wrangler@4 login
npx wrangler@4 deploy
```

It takes about a minute until every location serves the new files.

## Deploy automatically

The workflow [`site.yml`](../../.github/workflows/site.yml) deploys when a push
to `main` changes `site/`, or when started by hand on `main`. It never runs for
pull requests. Until the variable `DEPLOY_SITE` is `true`, it is skipped.

To set it up once:

1. In the Cloudflare dashboard open **Manage Account → Account API Tokens →
   Create Token**. Set the scope to **Specified Workers**, select only
   `cloudipam-site`, choose the Workers role **Editor** and set an end date.
   Copy the token: Cloudflare shows it once.
2. Copy the account ID from the **Workers & Pages** page.
3. In the GitHub repository open **Settings → Environments → New environment**
   and name it `site`. Under **Deployment branches and tags** choose **Selected
   branches and tags** and add `main`.
4. In that environment add the secrets `CLOUDFLARE_API_TOKEN` and
   `CLOUDFLARE_ACCOUNT_ID`. Never paste them into an issue, a pull request or a
   commit.
5. Under **Settings → Secrets and variables → Actions → Variables** add the
   repository variable `DEPLOY_SITE` with the value `true`.
6. Start the workflow **site** under **Actions** and check that it passes.

If Cloudflare refuses the deployment for missing permissions, widen the token
one step at a time. First add **Zone → Workers Routes → Write** for
`cloudipam.dev` only. If that is not enough, give the **Editor** role for all
Workers: custom domains do not support roles for a single Worker yet.
