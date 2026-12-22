-- Saved items: a signed-in buyer bookmarks a product to find it again.
create table saved_items (
  user_id bigint not null references users(id) on delete cascade,
  product_id bigint not null references products(id) on delete cascade,
  added_at timestamptz not null default now(),
  primary key (user_id, product_id)
);
