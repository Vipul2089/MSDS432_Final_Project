# Observability Fabric: running on Google Kubernetes Engine

| Field | Value |
| --- | --- |
| Document ID | GUIDE-002 |
| Version | 1.0 |
| Status | Current |
| Audience | Team members who deploy the system to their own Google Cloud project |
| Date | 2026-12-02 |
| Related | [High-level design §7.2](../design/hld.md#72-cloud-gke), [ADR-0015](../adr/0015-gke-deployment.md), [low-level design §7.1](../design/lld.md#71-environment-variables) |

The same services run on a small GKE cluster, with Google Cloud Storage in
place of SeaweedFS. The image is built by Cloud Build, so nothing is built on
your laptop. Every cloud setting lives in git-ignored `.env` files, so each
person can use their own project.

**Cost.** A one-node cluster costs about $0.15 an hour; the GKE free tier
covers the cluster fee. Storage and image builds at this size cost a few
cents. Run `make cloud-purge` when you finish (see [Cleaning up](#cleaning-up)).

## Prerequisites

Docker is not needed: Cloud Build builds the image.

| Tool | Install on macOS | Check |
| --- | --- | --- |
| Google Cloud CLI | `brew install --cask gcloud-cli`, then `gcloud auth login` | `gcloud --version` |
| `kubectl` | Comes with Docker Desktop, or `brew install kubectl` | `kubectl version --client` |
| GKE sign-in plugin for `kubectl` | `gcloud components install gke-gcloud-auth-plugin` | `gke-gcloud-auth-plugin --version` |

With the Homebrew install of the Google Cloud CLI, also add
`export PATH="/opt/homebrew/share/google-cloud-sdk/bin:$PATH"` to `~/.zshrc`
and open a new terminal; otherwise `kubectl` cannot find the plugin. Other
systems: see [Install the gcloud CLI](https://cloud.google.com/sdk/docs/install).

You also need a Google Cloud project with billing enabled, where you are
Owner, or Editor and Storage Admin.

## One-time setup

Set these for your project, then run the commands in the same terminal:

```sh
PROJECT=your-project-id
REGION=us-central1
BUCKET=$PROJECT-data
SA=obsfabric-storage@$PROJECT.iam.gserviceaccount.com

gcloud services enable container.googleapis.com artifactregistry.googleapis.com \
  cloudbuild.googleapis.com storage.googleapis.com iam.googleapis.com --project $PROJECT
gcloud artifacts repositories create obsfabric --repository-format docker \
  --location $REGION --project $PROJECT
gcloud storage buckets create gs://$BUCKET --project $PROJECT --location $REGION \
  --uniform-bucket-level-access --public-access-prevention --soft-delete-duration 0
gcloud iam service-accounts create obsfabric-storage --project $PROJECT
gcloud storage buckets add-iam-policy-binding gs://$BUCKET \
  --member serviceAccount:$SA --role roles/storage.objectUser
gcloud storage hmac create $SA --project $PROJECT   # prints the key once
```

If the IAM binding says the service account does not exist, wait a few
seconds and run it again; new accounts take a moment to appear.

Then fill in the two settings files:

1. In `.env` at the repository root, set `GCP_PROJECT` (and `GCP_REGION` if
   it is not `us-central1`).
2. Copy `deploy/k8s/base/.env.example` to `deploy/k8s/base/.env`. Set the
   bucket name, the HMAC access ID and secret, and new passwords.

## Each session

In a new terminal, set `PROJECT` and `REGION` again as in the setup, then:

```sh
make cloud-image-build    # about 3 minutes
gcloud container clusters create obsfabric --project $PROJECT --zone $REGION-a \
  --machine-type e2-standard-4 --num-nodes 1 --disk-size 50   # about 7 minutes
make gke-deploy
kubectl -n obsfabric get pods    # wait until every pod shows 1/1 Running
```

Creating the cluster also points `kubectl` at it, and `make gke-deploy`
prints which cluster it deploys to. The pods are ready in about two minutes.
`ingest` restarts a few times until OpenSearch has started; that is expected.

## Opening Grafana and the search API

Nothing is exposed to the internet. Forward the ports to your laptop, each in
its own terminal, and leave the commands running:

```sh
kubectl -n obsfabric port-forward svc/grafana 3000:3000
kubectl -n obsfabric port-forward svc/router 8080:8080
```

The dashboard is then at <http://localhost:3000/d/obs-system-health>, without
a login for viewing. To edit, sign in as `admin` with the
`GRAFANA_ADMIN_PASSWORD` from `deploy/k8s/base/.env`. If the local Docker
Compose stack already uses port 3000 or 8080, stop it with `make down`, or
use another local port, such as `3001:3000`.

## Loading data and the lifecycle demo

`loadgen` runs inside the ingest pod, which holds the inbox disk:

```sh
POD=$(kubectl -n obsfabric get pod -l app=ingest -o name | cut -d/ -f2)
kubectl -n obsfabric cp data/raw/nslkdd $POD:/tmp/nslkdd -c ingest
kubectl -n obsfabric exec $POD -c ingest -- loadgen \
  -input /tmp/nslkdd/KDDTrain+.txt,/tmp/nslkdd/KDDTest+.txt -target-gb 0.3 -backfill 6h
```

For the lifecycle demo, switch to the demo policy before loading. Data then
reaches HOT, WARM and COLD in about four minutes:

```sh
kubectl -n obsfabric exec postgres-0 -- sh -c 'psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -c "
  BEGIN; UPDATE tier_policies SET is_active = false;
  UPDATE tier_policies SET is_active = true WHERE policy_name = '\''demo'\''; COMMIT;"'
```

For live mode, replace `-target-gb 0.3 -backfill 6h` with `-live -rate 1000`,
and stop it with Ctrl+C.

## Cleaning up

```sh
make cloud-purge
```

It lists, then deletes after you type `yes`, everything that costs money: GKE
clusters, their leftover disks, the data in the bucket, Cloud Build uploads and
logs, and the images. It keeps the project, the empty bucket and image
repository, and the service account and its key, which cost nothing. The next
session therefore starts again at [Each session](#each-session).

## Giving a teammate access

The project owner runs:

```sh
for role in roles/editor roles/storage.admin; do
  gcloud projects add-iam-policy-binding PROJECT_ID \
    --member user:TEAMMATE_EMAIL --role $role
done
```

Editor covers the cluster, Cloud Build and the images. It does not include
reading or deleting objects in buckets, which `make cloud-purge` needs, so
Storage Admin is added too.

## Revision history

| Version | Date | Author | Change |
| --- | --- | --- | --- |
| 1.0 | 2026-12-02 | Group 6 | First version |
