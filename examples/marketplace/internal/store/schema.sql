create table users (
  id bigserial primary key,
  email text not null unique,
  name text not null,
  pass_hash text not null,
  role text not null default 'buyer' check (role in ('buyer','seller','admin')),
  created_at timestamptz not null default now()
);
create table sessions (
  token_hash text primary key,
  user_id bigint not null references users(id) on delete cascade,
  expires_at timestamptz not null
);
create table sellers (
  id bigserial primary key,
  user_id bigint not null unique references users(id),
  slug text not null unique,
  name text not null,
  tagline text not null default '',
  about text not null default '',
  location text not null default '',
  contact_email text not null default '',
  accent text not null default '#2f4a3a',
  status text not null default 'pending' check (status in ('pending','approved','suspended')),
  verified boolean not null default false,
  seeded boolean not null default false,
  created_at timestamptz not null default now()
);
create table products (
  id bigserial primary key,
  seller_id bigint not null references sellers(id),
  slug text not null unique,
  title text not null,
  description text not null default '',
  specs text not null default '',
  category text not null,
  price_cents bigint not null check (price_cents > 0),
  status text not null default 'draft' check (status in ('draft','published','hidden')),
  art text not null default '',
  art_color text not null default '',
  seeded boolean not null default false,
  sales int not null default 0,
  created_at timestamptz not null default now()
);
create index products_seller on products(seller_id);
create table variants (
  id bigserial primary key,
  product_id bigint not null references products(id) on delete cascade,
  name text not null,
  stock int not null check (stock >= 0),
  price_cents bigint check (price_cents > 0),
  position int not null default 0
);
create table images (
  id bigserial primary key,
  product_id bigint not null references products(id) on delete cascade,
  content_type text not null,
  data bytea not null,
  position int not null default 0
);
create table cart_items (
  cart text not null,
  variant_id bigint not null references variants(id) on delete cascade,
  qty int not null check (qty > 0),
  added_at timestamptz not null default now(),
  primary key (cart, variant_id)
);
create table orders (
  id text primary key,
  user_id bigint not null references users(id),
  email text not null,
  ship_name text not null,
  ship_line1 text not null,
  ship_city text not null,
  ship_region text not null default '',
  ship_postcode text not null,
  ship_country text not null,
  phone text not null default '',
  delivery_method text not null,
  subtotal_cents bigint not null,
  delivery_cents bigint not null,
  total_cents bigint not null,
  asset text not null,
  amount text not null,
  rate text not null default '',
  status text not null default 'pending_payment'
    check (status in ('pending_payment','verifying','paid','expired','cancelled','refunded')),
  flag text not null default '',
  intent_id text unique,
  pay_address text not null default '',
  expires_at timestamptz not null,
  paid_at timestamptz,
  created_at timestamptz not null default now()
);
create index orders_user on orders(user_id);
create table seller_orders (
  id bigserial primary key,
  order_id text not null references orders(id),
  seller_id bigint not null references sellers(id),
  subtotal_cents bigint not null,
  delivery_cents bigint not null,
  fee_cents bigint not null,
  status text not null default 'pending_payment'
    check (status in ('pending_payment','paid','processing','shipped','delivered','cancelled','refund_pending','refunded')),
  tracking text not null default '',
  refund_ref text not null default '',
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now()
);
create index seller_orders_order on seller_orders(order_id);
create index seller_orders_seller on seller_orders(seller_id);
create table order_items (
  id bigserial primary key,
  seller_order_id bigint not null references seller_orders(id),
  product_id bigint not null references products(id),
  variant_id bigint not null references variants(id),
  title text not null,
  variant_name text not null,
  unit_cents bigint not null,
  qty int not null check (qty > 0)
);
create index order_items_so on order_items(seller_order_id);
create table order_events (
  id bigserial primary key,
  order_id text not null references orders(id),
  at timestamptz not null default now(),
  text text not null
);
create index order_events_order on order_events(order_id);
create table processed_events (
  event_id text primary key,
  type text not null,
  received_at timestamptz not null default now(),
  result text not null
);
create table reports (
  id bigserial primary key,
  product_id bigint not null references products(id),
  user_id bigint references users(id),
  reason text not null,
  status text not null default 'open' check (status in ('open','closed')),
  created_at timestamptz not null default now()
);
create table reviews (
  id bigserial primary key,
  product_id bigint not null references products(id) on delete cascade,
  user_id bigint not null references users(id),
  rating int not null check (rating between 1 and 5),
  body text not null default '',
  created_at timestamptz not null default now(),
  unique (product_id, user_id)
);
create table settings (
  key text primary key,
  value text not null
);
