# Kenwerk on Kubernetes: the Helm chart and the Terraform module

Written for: operators with a Kubernetes cluster and a PostgreSQL. Spec 099 holds the reasons behind each choice. [install.md](install.md#kubernetes) describes the chart's two modes.

> **Status: the chart and the module are checked in CI (helm lint, helm template, kubeconform; OpenTofu and Terraform validate), not yet on a cluster.** The published chart and images exist from the first release on.

## The chart from its repository

Each release publishes the chart on ghcr.io, as an OCI artifact signed like the images:

```sh
helm install wiki oci://ghcr.io/dr1ns0menop/charts/kenwerk --version 0.1.0 \
  --set publicUrl=https://wiki.example.com --set databaseInit.enabled=true
```

The chart's version is the release without its `v`; it pulls the images of that release. Check the signature with `cosign verify ghcr.io/dr1ns0menop/charts/kenwerk:0.1.0` and the identity options of [install.md](install.md#checking-what-you-downloaded).

The chart holds no secret. It reads a Secret, `kenwerk` by default, with:

| Key | Holds |
|---|---|
| `database-url` | The application role, such as `postgres://kenwerk_app:...@db:5432/kenwerk?sslmode=verify-full` |
| `migrate-database-url` | The owner of the tables, which migrates |
| `master-key` | 32 random bytes: `head -c 32 /dev/urandom > master-key` |
| `backup-key` | The key that encrypts the backups: `head -c 32 /dev/urandom \| base64 > backup-key`. Only the worker reads it. Without it no backup is made |
| `database-ca.pem` | Optional: the certificate of the database's CA |
| `metrics-token` | Optional: turns on `/metrics` |
| `nextcloud-client-secret` | Optional: the client secret of the Nextcloud connection, as `KENWERK_NEXTCLOUD_CLIENT_SECRET`; the screen then only shows that it is set |
| `ai-key` | Optional: the key of the AI model, as `KENWERK_AI_KEY`; the screen then only shows that it is set |
| `ai-address` | Required with `ai-key`: the address of the AI, as `KENWERK_AI_ADDRESS`; the key only goes to that server |
| `pdf-password` | With `pdfHelper.enabled`: a long password for the PDF helper |
| `office-password` | With `officeHelper.enabled`: a long password for the office helper, another than the PDF helper's |

```sh
kubectl create secret generic kenwerk --from-literal=database-url=... \
  --from-literal=migrate-database-url=... --from-file=master-key=master-key \
  --from-file=backup-key=backup-key
```

The server's containers get only `database-url`, `master-key` and the CA, each as a file; the worker alone gets `migrate-database-url` and `backup-key` (spec 120).

**`databaseInit.enabled=true`** makes the application role before each start, as the owner: for a managed database, where no script runs when it is made. It refuses a role that is the owner or holds more rights than it needs. Leave it off when your database team makes the role, as `deploy/install-lxc.sh` does.

Other values: `ingress.annotations` for a cloud's load balancer, `extraObjects` for its own resources such as a certificate, `extraEnv` for any setting of [install.md](install.md).

## The helpers

**`pdfHelper.enabled=true`** runs the helper that makes PDFs of exports, and **`officeHelper.enabled=true`** the one that opens office files as a PDF: two halves of the image `kenwerk-pdf` of the same release, never one pod (SEC-513). The chart points the app at each, with its password from the Secret. Each runs on the rules of spec 115:

- a NetworkPolicy lets in only the app's pods, on the helper's port, and lists egress with no rule, so the helper reaches nobody, DNS included;
- no service-account token, no service links, `RuntimeDefault` seccomp, not as root;
- a read-only root, no capabilities, no escalation;
- scratch folders in memory with a `sizeLimit`, and limits on memory and CPU: 2 GiB and 2 CPUs for the PDF helper, 1 GiB and 1 CPU for the office helper, in `resources`.

**A NetworkPolicy does nothing on a network plugin that does not enforce it.** Check yours does, as Calico and Cilium do, before you rely on it. The password still keeps others out. Kubernetes limits processes per node, through the kubelet's `podPidsLimit`, not per pod: set it on the nodes. `scripts/deploy-check.sh helm` checks every rule above on the rendered chart.

For Collabora instead of the office helper, leave `officeHelper` off, run Collabora with the settings of [install.md](install.md#helpers-and-what-they-may-reach), and set `KENWERK_COLLABORA_URL` in `extraEnv`.

## The Terraform and OpenTofu module

`deploy/terraform/modules/kenwerk` does the above for you: it generates the application's password and `master.key`, writes the Secret, and installs the chart with `databaseInit` on. It uses only the `helm`, `kubernetes` and `random` providers, so it works on any cluster; you configure those providers for yours. It works with OpenTofu 1.6 and later and with Terraform 1.5 and later.

```hcl
module "kenwerk" {
  source        = "github.com/Dr1nS0menOp/Kenwerk//deploy/terraform/modules/kenwerk?ref=v0.1.0"
  namespace     = "kenwerk"
  public_url    = "https://wiki.example.com"
  chart_version = "0.1.0"
  image_tag     = "v0.1.0"
  database = {
    host           = "db.example.com"
    owner_username = "kenwerk_owner"
    owner_password = var.owner_password
    sslmode        = "verify-full"
  }
  ingress = { enabled = true, class_name = "nginx", tls_secret = "wiki-tls" }
}
```

Two examples:

- `examples/kubernetes`: a cluster and a database you have.
- `examples/google-cloud`: everything on Google Cloud, see [deploy-google-cloud.md](deploy-google-cloud.md).

**The state holds the secrets**: both passwords and `master.key`. Keep it encrypted, with OpenTofu's state encryption or an encrypted backend, and copy `master.key` to a password safe. A `tofu destroy` deletes the Secret, and the key with it.

## Backups and upgrades

The chart runs the worker of spec 120, `kenwerk worker run`, in a container `backup`: beside the server in mode `single`, because the data volume can be mounted by one node only, and as the Deployment `<release>-backup` with one replica in mode `split`. It alone holds the owner of the tables and the backup key. It migrates, so the server waits on its page until it has; it signs the audit checkpoints; and it backs up the database, the files, `master.key` and the Secret's files, encrypted, into the volume claim `<release>-backups`, every 4 hours by default and keeping 42. The console's backup page sets the schedule, and Overview, Worker shows the worker. Its log: `kubectl logs deploy/<release> -c backup`, or `kubectl logs deploy/<release>-backup` in mode `split`.

| Value | Default | |
|---|---|---|
| `backup.interval`, `backup.keep` | `4h`, `42` | The worker's own schedule, while the console cannot answer |
| `backup.image` | the backup image of the chart's release | It holds `pg_dump` and `gpg` |
| `backup.persistence.size`, `.storageClass`, `.existingClaim` | `20Gi` | The volume of the backups |

The backups sit in the cluster. Copy them off it, such as with a snapshot of the volume to other storage, and keep the backup key in a password safe. An upgrade waits for a backup noted in the last 24 hours (ADR-040); the worker notes each of its own. See [upgrade.md](upgrade.md#moving-to-the-worker-on-packages-and-kubernetes) for an installation from before.

**No restore from the console on Kubernetes.** `master.key` comes from the Secret, which a restore cannot write, so the worker does not offer to restore and the console's restore section says so (spec 120, D11). Restore by hand: scale the Deployments to 0, restore the database dump with `pg_restore` as the owner, put the files back on the data volume, and set `master-key` in the Secret to the backup's `master.key`, each decrypted with the backup key as [backup-restore.md](backup-restore.md) says. Then scale up again.
