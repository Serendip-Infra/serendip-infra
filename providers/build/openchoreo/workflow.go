package openchoreo

import (
	"fmt"

	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// Serendip's own build workflow (plan decision 1, T001 item 3): check
// out, then build and push with podman, outputting the commit (on the
// checkout node) and the image (on the build-push node). There's no
// generate-workload step and no ExternalSecret: the provider reads the
// outputs from the Argo Workflow, and the Git credential is a plain
// Secret named <run>-git that the build reconciler creates only when
// there is one.
//
// Templating: ${...} is OpenChoreo's CEL and {{...}} is Argo's. The
// scripts mustn't contain "{{", which Argo would try to expand.
const (
	WorkflowName = "serendip-dockerfile"
	// runTTL is how long a finished run, its pods and their logs are
	// kept (plan decision 5). Completed pods hold their emptyDir until
	// then, which is why it's short.
	runTTL = "1h"

	checkoutImage  = "alpine/git:v2.52.0"
	buildPushImage = "ghcr.io/openchoreo/podman-runner:v1.2"
	// websiteImage serves a plain website, as a user without rights, on 8080.
	websiteImage = "docker.io/nginxinc/nginx-unprivileged:1.29-alpine"

	// The output parameters T006 reads, and the steps carrying them.
	CheckoutStep  = "checkout"
	BuildPushStep = "build-push"
	CommitOutput  = "commit"
	// CommittedOutput is the commit's committer date, ISO 8601 with its
	// offset (spec 030 plan decision 15).
	CommittedOutput = "committed"
	ImageOutput     = "image"
	// PortOutput is the lowest TCP port the image exposes, or empty.
	PortOutput      = "port"
	GitSecretSuffix = "-git"
)

// checkoutScript clones the branch's head, or fetches one commit, using
// the mounted <run>-git Secret's username and password through
// GIT_ASKPASS when it exists.
//
// Only this step may see the credential, and nothing of it may reach the
// workspace the build step shares (the askpass script stays in this
// container's /tmp; the remote in .git/config is the plain URL): the API
// lets someone without the Secret's value change which code the build step
// runs (RP-044).
const checkoutScript = `if [ -f /etc/git-secret/password ]; then
  printf '#!/bin/sh\ncase "$1" in Username*) cat /etc/git-secret/username 2>/dev/null || echo git;; *) cat /etc/git-secret/password;; esac\n' > /tmp/askpass
  chmod +x /tmp/askpass
  export GIT_ASKPASS=/tmp/askpass
fi
export GIT_TERMINAL_PROMPT=0
if [ -n "$COMMIT" ]; then
  git init -q /mnt/vol/src && cd /mnt/vol/src
  git remote add origin "$REPO"
  git fetch -q --depth 1 origin "$COMMIT"
  git checkout -q FETCH_HEAD
else
  git clone -q --single-branch --branch "$BRANCH" --depth 1 -- "$REPO" /mnt/vol/src
  cd /mnt/vol/src
fi
git rev-parse HEAD | tr -d '\n' > /tmp/commit
git show -s --format=%cI HEAD | tr -d '\n' > /tmp/committed
echo "checked out $(cat /tmp/commit)"
`

// buildPushScript builds the Dockerfile and pushes the image tagged with
// the commit's first 12 characters. It runs privileged without user
// namespaces (RP-038): kind's OCI hook fails inside one. A path or
// Dockerfile that a symlink in the repository points outside the checkout
// is refused (RP-040). When there's nothing to build where it looked, it
// lists the folders that do have one, for the console to offer (spec 035
// item 56): at most 60, and only names a
// source's path may have. A name with a line break could fake an entry, so
// it's left out. The console reads two more of its lines: that there's no
// Dockerfile anywhere, and "storing the image", where its log's next stage
// starts (item 57).
//
// With a home page it's a plain website (item 58): the folder's files are
// copied beside a Dockerfile of Serendip's own, without hidden files
// (.well-known stays) and links, which could name a file outside the
// folder. Its tag names the folder and page too, so changing them alone
// makes another image. Without a Dockerfile, or that page, it lists the
// folder's pages for the console to offer.
const buildPushScript = `mkdir -p /etc/containers
printf '[storage]\ndriver = "overlay"\nrunroot = "/storage/run"\ngraphroot = "/storage/graph"\n' > /etc/containers/storage.conf
TAG=$(echo "$COMMIT" | cut -c1-12)
SRC="$PUSH/$REPO_NAME:$TAG"
pages() {
  cd /mnt/vol/src
  if [ -d "$APP_PATH" ]; then cd "$APP_PATH"; fi
  find . -maxdepth 1 -type f \( -name '*.html' -o -name '*.htm' \) -print | sed 's|^\./||' | grep -E '^[A-Za-z0-9_][A-Za-z0-9._-]*$' | sort | head -n 60 | sed 's/^/found a page: /' >&2
  exit 1
}
elsewhere() {
  if [ -n "$HOME_PAGE" ]; then pages; fi
  cd /mnt/vol/src
  [ -n "$(find . -name .git -prune -o -type f -path "*/$DOCKERFILE" -print | head -n 1)" ] || echo "there's no $DOCKERFILE anywhere in the repository" >&2
  find . \( -name .git -o -name '*
*' \) -prune -o -type f -path "*/$DOCKERFILE" -print | sed "s|/$DOCKERFILE\$||; s|^\./||" | grep -E '^[A-Za-z0-9._/-]+$' | grep -v '^-' | sort | head -n 60 | sed 's/^/found one in: /' >&2
  pages
}
[ -d "/mnt/vol/src/$APP_PATH" ] || { echo "there's no folder $APP_PATH" >&2; elsewhere; }
cd "/mnt/vol/src/$APP_PATH"
case "$(pwd -P)/" in /mnt/vol/src/*) ;; *) echo "the build path leaves the repository" >&2; exit 1;; esac
if [ -n "$HOME_PAGE" ]; then
  case "$(pwd -P)/" in */.*) echo "a hidden folder isn't served" >&2; exit 1;; esac
  TAG="$TAG-$(printf '%s\n' "$APP_PATH" "$HOME_PAGE" | sha256sum | cut -c1-8)"
  SRC="$PUSH/$REPO_NAME:$TAG"
  SITE=/mnt/vol/src/.git/serendip-site
  rm -rf "$SITE"
  mkdir -p "$SITE/files"
  tar -cf - --exclude=./.git . | tar -xf - -C "$SITE/files"
  find "$SITE/files" -mindepth 1 \( -name '.*' ! -name .well-known -o -type l \) -prune -exec rm -rf {} +
  chmod -R a+rX "$SITE/files"
  [ -f "$SITE/files/$HOME_PAGE" ] || { echo "there's no page $HOME_PAGE in $APP_PATH" >&2; pages; }
  case "$HOME_PAGE" in */*) OPEN="return 302 $HOME_PAGE" ;; *) OPEN="rewrite ^ /$HOME_PAGE last" ;; esac
  cd "$SITE"
  printf '%s\n' 'server {' '  listen 8080;' '  server_tokens off;' '  absolute_redirect off;' '  charset utf-8;' '  gzip on;' \
    '  gzip_types text/css text/javascript application/javascript application/json image/svg+xml;' '  root /usr/share/nginx/html;' \
    "  location = / { $OPEN; }" '  location / { try_files $uri $uri.html @folder; }' \
    '  location @folder { if (-d $request_filename) { rewrite ([^/]+)$ $1/ permanent; } }' '}' > site.conf
  printf '%s\n' "FROM $WEBSITE_IMAGE" 'COPY site.conf /etc/nginx/conf.d/default.conf' 'COPY files/ /usr/share/nginx/html/' 'EXPOSE 8080' > Dockerfile
  DOCKERFILE=Dockerfile
  echo "a plain website: $(find files -type f | wc -l | tr -d ' ') files, opening with $HOME_PAGE"
fi
[ -f "$DOCKERFILE" ] || { echo "there's no $DOCKERFILE in $APP_PATH" >&2; elsewhere; }
case "$(realpath "$DOCKERFILE")" in /mnt/vol/src/*) ;; *) echo "the Dockerfile leaves the repository" >&2; exit 1;; esac
podman build -t "$SRC" -f "$DOCKERFILE" .
echo "storing the image"
podman push --tls-verify=false "$SRC"
podman inspect "$SRC" | tr -d ' \t\n' | grep -o '"[0-9]*/tcp":{}' | tr -dc '0-9\n' | sort -n | head -n 1 | tr -d '\n' > /tmp/port
echo -n "$PULL/$REPO_NAME:$TAG" > /tmp/image
echo "pushed $SRC"
`

const clusterWorkflowsPath = "/apis/openchoreo.dev/v1alpha1/clusterworkflows"

func env(name, value string) map[string]any { return map[string]any{"name": name, "value": value} }

func param(name, value string) map[string]any { return map[string]any{"name": name, "value": value} }

func str(def string) map[string]any { return map[string]any{"type": "string", "default": def} }

// clusterWorkflow returns the serendip-dockerfile ClusterWorkflow, as
// T001 ran it.
func clusterWorkflow() kubernetes.Object {
	schema := map[string]any{
		"type":     "object",
		"required": []string{"repository", "image"},
		"properties": map[string]any{
			"repository": map[string]any{
				"type":     "object",
				"required": []string{"url"},
				"properties": map[string]any{
					"url":    map[string]any{"type": "string"},
					"branch": str("main"),
					"commit": str(""),
					"path":   str("."),
				},
			},
			"dockerfile": str("Dockerfile"),
			"homePage":   str(""),
			"image": map[string]any{
				"type":     "object",
				"required": []string{"repository"},
				"properties": map[string]any{
					"pushRegistry": str(pushRegistry),
					"pullRegistry": str(pullRegistry),
					"repository":   map[string]any{"type": "string"},
				},
			},
		},
	}
	checkout := map[string]any{
		"name": CheckoutStep,
		"container": map[string]any{
			"image":   checkoutImage,
			"command": []string{"sh", "-ec"},
			"args":    []string{checkoutScript},
			"env": []any{
				env("REPO", "{{workflow.parameters.repo}}"),
				env("BRANCH", "{{workflow.parameters.branch}}"),
				env("COMMIT", "{{workflow.parameters.commit}}"),
			},
			"volumeMounts": []any{
				map[string]any{"name": "workspace", "mountPath": "/mnt/vol"},
				map[string]any{"name": "git-secret", "mountPath": "/etc/git-secret", "readOnly": true},
			},
		},
		// Always named, and optional: an empty secretName makes the pod
		// invalid even with optional set (T001 item 3).
		"volumes": []any{map[string]any{
			"name":   "git-secret",
			"secret": map[string]any{"secretName": "{{workflow.parameters.git-secret}}", "optional": true},
		}},
		"outputs": map[string]any{"parameters": []any{
			map[string]any{"name": CommitOutput, "valueFrom": map[string]any{"path": "/tmp/commit"}},
			map[string]any{"name": CommittedOutput, "valueFrom": map[string]any{"path": "/tmp/committed"}},
		}},
	}
	buildPush := map[string]any{
		"name":   BuildPushStep,
		"inputs": map[string]any{"parameters": []any{map[string]any{"name": "commit"}}},
		"container": map[string]any{
			"image":   buildPushImage,
			"command": []string{"sh", "-ec"},
			"args":    []string{buildPushScript},
			"env": []any{
				env("COMMIT", "{{inputs.parameters.commit}}"),
				env("APP_PATH", "{{workflow.parameters.path}}"),
				env("DOCKERFILE", "{{workflow.parameters.dockerfile}}"),
				env("HOME_PAGE", "{{workflow.parameters.home-page}}"),
				env("WEBSITE_IMAGE", websiteImage),
				env("PUSH", "{{workflow.parameters.push-registry}}"),
				env("PULL", "{{workflow.parameters.pull-registry}}"),
				env("REPO_NAME", "{{workflow.parameters.image-repo}}"),
			},
			"securityContext": map[string]any{"privileged": true},
			"volumeMounts": []any{
				map[string]any{"name": "workspace", "mountPath": "/mnt/vol"},
				map[string]any{"name": "storage", "mountPath": "/storage"},
			},
		},
		"volumes": []any{map[string]any{"name": "storage", "emptyDir": map[string]any{"sizeLimit": "10Gi"}}},
		"outputs": map[string]any{"parameters": []any{
			map[string]any{"name": ImageOutput, "valueFrom": map[string]any{"path": "/tmp/image"}},
			map[string]any{"name": PortOutput, "valueFrom": map[string]any{"path": "/tmp/port", "default": ""}},
		}},
	}
	runTemplate := map[string]any{
		"apiVersion": "argoproj.io/v1alpha1",
		"kind":       "Workflow",
		"metadata": map[string]any{
			"name":      "${metadata.workflowRunName}",
			"namespace": "${metadata.namespace}",
		},
		"spec": map[string]any{
			"serviceAccountName": "workflow-sa",
			"entrypoint":         "build",
			"arguments": map[string]any{"parameters": []any{
				param("repo", "${parameters.repository.url}"),
				param("branch", "${parameters.repository.branch}"),
				param("commit", "${parameters.repository.commit}"),
				param("path", "${parameters.repository.path}"),
				param("dockerfile", "${parameters.dockerfile}"),
				param("home-page", "${parameters.homePage}"),
				param("git-secret", "${metadata.workflowRunName}"+GitSecretSuffix),
				param("push-registry", "${parameters.image.pushRegistry}"),
				param("pull-registry", "${parameters.image.pullRegistry}"),
				param("image-repo", "${parameters.image.repository}"),
			}},
			"volumeClaimTemplates": []any{map[string]any{
				"metadata": map[string]any{"name": "workspace"},
				"spec": map[string]any{
					"accessModes": []string{"ReadWriteOnce"},
					"resources":   map[string]any{"requests": map[string]string{"storage": "2Gi"}},
				},
			}},
			"templates": []any{
				map[string]any{"name": "build", "steps": []any{
					[]any{map[string]any{"name": CheckoutStep, "template": CheckoutStep}},
					[]any{map[string]any{
						"name": BuildPushStep, "template": BuildPushStep,
						"arguments": map[string]any{"parameters": []any{param("commit",
							fmt.Sprintf("{{steps.%s.outputs.parameters.%s}}", CheckoutStep, CommitOutput))}},
					}},
				}},
				checkout,
				buildPush,
			},
		},
	}
	return kubernetes.Object{
		APIVersion: apiVersion, Kind: "ClusterWorkflow",
		Metadata: kubernetes.ObjectMeta{Name: WorkflowName, Labels: managedBy},
		Spec: mustJSON(map[string]any{
			"workflowPlaneRef":   map[string]any{"kind": "ClusterWorkflowPlane", "name": WorkflowPlaneName},
			"ttlAfterCompletion": runTTL,
			"parameters":         map[string]any{"openAPIV3Schema": schema},
			"runTemplate":        runTemplate,
		}),
	}
}
