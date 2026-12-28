# Public sites

Kenwerk writes public sites as plain files. It never serves them: a web server of your own does (ADR-010).

## Set-up

1. Set `KENWERK_PUBLISH_DIR` to a folder that both the API and the worker can write to: a withdrawal happens in the API.
2. Turn on public sites and public links under Administration, Security, Export and publishing.
3. Point a web server at `<folder>/<site>/live` for a site, and at `<folder>/links` for public links.

Two installations must not share this folder: give each a folder of its own. Kenwerk removes the folder of a site or a link that is gone from its own record, and only when it made that folder itself. It leaves everything else alone. When it starts, its log names the other sites and links in the folder. What it reports stays public until you remove it. Look there after you restored a backup as well: a site or a link that was made after that backup is not known any more.

To take a site off the web, remove `<folder>/<site>`. The log never names the folder of a link, because that name is its secret address. It gives the first 12 characters of the SHA-256 of that name, as `hash`, and when the folder last changed, as `changed`. This shows both for every link, with the folder's name behind them:

```sh
cd <folder>/links
for name in *; do
  printf '%s  %s  %s\n' "$(printf %s "$name" | sha256sum | cut -c 1-12)" "$(date -u -r "$name" +%Y-%m-%dT%H:%M:%SZ)" "$name"
done
```

Open `<folder>/links/<name>/index.html` to see which page it is, and remove `<folder>/links/<name>` to close it. Do not keep the output: whoever has such a name can read the page.

A copy that was restored from a backup knows the same sites as the original. Give a restored copy a folder of its own before you start it.

`live` is a link to the current build, changed in one atomic step. The folder name of a site is on its page in Space settings.

## Headers

Every page carries a Content Security Policy in a meta tag, and loads nothing from elsewhere. A web server can do more, which is worth it (SEC-382). For nginx:

```nginx
add_header Content-Security-Policy "default-src 'none'; img-src 'self'; style-src 'self'; script-src 'self'; connect-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'" always;
add_header X-Content-Type-Options nosniff always;
add_header Referrer-Policy no-referrer always;
```

For Caddy:

```caddy
header {
    Content-Security-Policy "default-src 'none'; img-src 'self'; style-src 'self'; script-src 'self'; connect-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"
    X-Content-Type-Options nosniff
    Referrer-Policy no-referrer
}
```

Keep the folder out of the reach of the instance's own address, and do not list its contents: the address of a public link is what protects it.

## PDF

PDF needs the helper process: `docker compose --profile pdf up -d`, and `KENWERK_PDF_URL=http://pdf:3000`. It gets only HTML that Kenwerk made, and needs no outside network. Office files open as a PDF through another helper, `office`, on request of someone who may see them; it gets the content and the extension of the file. To use Collabora for them instead, set `KENWERK_COLLABORA_URL` ([install.md](install.md#helpers-and-what-they-may-reach)).
