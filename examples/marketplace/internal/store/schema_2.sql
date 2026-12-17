-- Disputes: a buyer opens one about one seller's part of an order; the buyer, that seller and the
-- marketplace admin write to one thread until the admin resolves it.
create table disputes (
  id bigserial primary key,
  seller_order_id bigint not null references seller_orders(id),
  order_id text not null references orders(id),
  buyer_id bigint not null references users(id),
  seller_id bigint not null references sellers(id),
  status text not null default 'open' check (status in ('open','resolved')),
  outcome text not null default '',
  created_at timestamptz not null default now(),
  resolved_at timestamptz
);
create unique index disputes_one_open_per_part on disputes (seller_order_id) where status = 'open';
create table dispute_messages (
  id bigserial primary key,
  dispute_id bigint not null references disputes(id) on delete cascade,
  user_id bigint not null references users(id),
  role text not null check (role in ('buyer','seller','admin')),
  body text not null,
  at timestamptz not null default now()
);
