import type { Need } from "../lib/attention";
import { Link } from "../lib/router";
import { formatAge } from "../lib/time";
import { Icon } from "./Icon";
import { Expand } from "./Small";
import { statusIcon } from "./Status";

const shownAtFirst = 5;

/** Needs lists what needs a person, worst first: five, and the rest one step away. */
export function Needs({ items, now, atFirst = shownAtFirst }: { items: Need[]; now: Date; atFirst?: number }) {
  if (items.length === 0) return null;
  return (
    <>
      <Rows items={items.slice(0, atFirst)} now={now} />
      {items.length > atFirst && (
        <Expand title={`Show ${items.length - atFirst} more`}>
          <Rows items={items.slice(atFirst)} now={now} />
        </Expand>
      )}
    </>
  );
}

function Rows({ items, now }: { items: Need[]; now: Date }) {
  return (
    <ul className="needs">
      {items.map((n) => (
        <li key={n.key}>
          <Link className="need" to={n.to}>
            <span className={`status status--${n.kind}`}>
              <Icon name={statusIcon[n.kind]} size={18} />
            </span>
            <span className="need-body">
              <span className="need-title">{n.title}</span>
              {(n.detail || n.at) && (
                <span className="field-hint">
                  {n.detail}
                  {n.detail && n.at && " · "}
                  {n.at && <time dateTime={n.at}>{formatAge(n.at, now)}</time>}
                </span>
              )}
            </span>
            <Icon name="next" size={16} />
          </Link>
        </li>
      ))}
    </ul>
  );
}
