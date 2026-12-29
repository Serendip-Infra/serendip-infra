// Which port an image listens on (spec 035 item 48): the image says it
// itself, and the server reads it from the registry.
import { useEffect, useState } from "react";
import { apiFetch } from "../api/client";

export interface ImagePorts {
  /** "notFound" is the registry's word; "unreadable" is every other failure. */
  state: "read" | "notFound" | "unreadable";
  ports: number[];
}

const readPorts = (project: string, image: string, signal?: AbortSignal) =>
  apiFetch<ImagePorts>("GET", `/v1/projects/${encodeURIComponent(project)}/imagePorts?image=${encodeURIComponent(image)}`, undefined, signal);

/** The answer for image, "reading" until there is one, undefined for no image. It asks once typing stops. */
export function useImagePorts(project: string | undefined, image: string | undefined, wait = 600): ImagePorts | "reading" | undefined {
  const name = image?.trim() ?? "";
  const [got, setGot] = useState<{ name: string; answer: ImagePorts | undefined }>();
  useEffect(() => {
    if (!project || !name) return;
    const ctrl = new AbortController();
    const timer = setTimeout(() => {
      readPorts(project, name, ctrl.signal)
        .then((answer) => setGot({ name, answer }))
        // Without an answer the form is as it was: the port is typed in.
        .catch(() => !ctrl.signal.aborted && setGot({ name, answer: undefined }));
    }, wait);
    return () => {
      clearTimeout(timer);
      ctrl.abort();
    };
  }, [project, name, wait]);
  if (!project || !name) return undefined;
  return got?.name === name ? got.answer : "reading";
}

// The port well-known images listen on when nothing is changed, by the last
// part of their name: for when the registry can't be asked.
const ports: Record<string, number> = {
  nginx: 80,
  httpd: 80,
  caddy: 80,
  wordpress: 80,
  ghost: 2368,
  grafana: 3000,
  redis: 6379,
  valkey: 6379,
  postgres: 5432,
  mysql: 3306,
  mariadb: 3306,
  mongo: 27017,
  rabbitmq: 5672,
  "nginx-unprivileged": 8080,
};

/** nginx:1.27, docker.io/library/nginx or ghcr.io/a/nginx@sha256:… are all nginx. */
export function usualPort(image: string): number | undefined {
  const name = image.trim().split("@")[0]!.split("/").at(-1)!.split(":")[0]!;
  return Object.hasOwn(ports, name) ? ports[name] : undefined;
}

/** The port to suggest for image: what it says, or else the usual one. */
export function suggestedPort(image: string, said: ImagePorts | "reading" | undefined): number | undefined {
  const usual = usualPort(image);
  if (!said || said === "reading" || said.ports.length === 0) return usual;
  return usual !== undefined && said.ports.includes(usual) ? usual : said.ports[0];
}
