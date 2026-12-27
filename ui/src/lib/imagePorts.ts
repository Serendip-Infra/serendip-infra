// The port well-known images listen on when nothing is changed, by the last
// part of their name. Only a suggestion in the form: a person can change it.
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
