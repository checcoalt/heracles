import { Link } from 'react-router-dom';
import type { ImageUser } from './types';

/** What a user is, in a few words, or why it could not be read. */
function what(u: ImageUser): string {
  if (u.loadError) return u.loadError;
  if (u.kind === 'nodeType') return 'node type';
  return u.running ? 'scenario, running now' : 'scenario';
}

/** Node types and scenarios as links, each with what it is. */
export function UserList({ users }: { users: readonly ImageUser[] }) {
  return (
    <ul className="sc-vm-users">
      {users.map((u) => (
        <li key={`${u.kind}:${u.id}`}>
          <Link to={u.kind === 'nodeType' ? `/my-nodes/${u.id}` : `/scenarios/${u.id}`}>{u.name}</Link>
          <span className="sc-vm-sub">{what(u)}</span>
        </li>
      ))}
    </ul>
  );
}
