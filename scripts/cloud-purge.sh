#!/usr/bin/env bash
# Deletes every Google Cloud resource of this project that can cost money:
# GKE clusters, persistent disks, the data in the object store bucket, Cloud
# Build source uploads and the images in Artifact Registry. It keeps the
# project and what is free when empty (buckets, image repository, service
# account and its HMAC key, enabled APIs), so the next deployment needs no
# new setup. Lists what it will delete and asks first, unless FORCE=1.
set -euo pipefail

: "${GCP_PROJECT:?}" "${GCP_REGION:?}" "${GCS_BUCKET:?}"
P=(--project "$GCP_PROJECT")
REPO="$GCP_REGION-docker.pkg.dev/$GCP_PROJECT/obsfabric/obsfabric"
# Cloud Build keeps uploaded sources and build logs in buckets of its own.
BUILD_BUCKETS=("${GCP_PROJECT}_cloudbuild"
  "$(gcloud projects describe "$GCP_PROJECT" --format='value(projectNumber)')-$GCP_REGION-cloudbuild-logs")

objects() { gcloud storage ls "gs://$1/**" 2>/dev/null | grep -c . || true; }

clusters=$(gcloud container clusters list "${P[@]}" --format='value(name,location)')
images=$(gcloud artifacts docker images list "$REPO" --format='value[separator=@](package,version)' 2>/dev/null || true)
data_objects=$(objects "$GCS_BUCKET")
build_objects=$(( $(objects "${BUILD_BUCKETS[0]}") + $(objects "${BUILD_BUCKETS[1]}") ))

echo "Project $GCP_PROJECT. This will DELETE:"
echo "  GKE clusters:              ${clusters:-none}"
echo "  Objects in gs://$GCS_BUCKET: $data_objects (Bronze and COLD data)"
echo "  Cloud Build uploads and logs: $build_objects"
echo "  Images in Artifact Registry: $(grep -c . <<<"$images" || true)"
echo "  Persistent disks left after the clusters are deleted"
echo "It keeps the project, the empty buckets and image repository, the service"
echo "account and its HMAC key: these cost nothing."

if [[ -z "$clusters" && "$data_objects" == 0 && "$build_objects" == 0 && -z "$images" ]] &&
  [[ -z "$(gcloud compute disks list "${P[@]}" --format='value(name)')" ]]; then
  echo "Nothing to delete."
  exit 0
fi
if [[ "${FORCE:-}" != 1 ]]; then
  read -r -p "Type yes to delete: " answer
  [[ "$answer" == yes ]] || { echo "Nothing deleted."; exit 1; }
fi

while read -r name location; do
  [[ -n "$name" ]] && gcloud container clusters delete "$name" --location "$location" "${P[@]}" --quiet
done <<<"$clusters"

# Disks created for the cluster's volumes outlive the cluster.
while read -r name zone; do
  [[ -n "$name" ]] && gcloud compute disks delete "$name" --zone "$zone" "${P[@]}" --quiet
done < <(gcloud compute disks list "${P[@]}" --filter='-users:*' --verbosity error --format='value(name,zone.basename())')

[[ "$data_objects" == 0 ]] || gcloud storage rm "gs://$GCS_BUCKET/**" --quiet
for b in "${BUILD_BUCKETS[@]}"; do
  [[ "$(objects "$b")" == 0 ]] || gcloud storage rm "gs://$b/**" --quiet
done
while read -r image; do
  # Deleting a multi-platform image also deletes its parts, listed separately.
  [[ -n "$image" ]] && gcloud artifacts docker images describe "$image" >/dev/null 2>&1 &&
    gcloud artifacts docker images delete "$image" --delete-tags --quiet
done <<<"$images"

echo "Done. Left in the project:"
gcloud compute instances list "${P[@]}" --format='value(name)' | sed 's/^/  VM: /'
gcloud compute disks list "${P[@]}" --format='value(name)' | sed 's/^/  disk: /'
echo "  objects in gs://$GCS_BUCKET: $(objects "$GCS_BUCKET")"
