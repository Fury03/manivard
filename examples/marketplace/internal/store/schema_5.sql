-- Audit log: one row per action an admin takes. Append-only: the application never updates or deletes it.
create table audit_log (
  id bigserial primary key,
  at timestamptz not null default now(),
  actor_id bigint not null references users(id),
  action text not null,
  target_type text not null,
  target_id text not null,
  detail text not null default ''
);
create index audit_log_at on audit_log(at desc);
