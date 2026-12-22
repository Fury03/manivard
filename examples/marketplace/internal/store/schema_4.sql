-- Enquiries: a signed-in buyer asks a seller a question about a product; the seller answers once.
-- Answered ones are shown on the product page.
create table enquiries (
  id bigserial primary key,
  product_id bigint not null references products(id) on delete cascade,
  seller_id bigint not null references sellers(id),
  buyer_id bigint not null references users(id),
  question text not null check (length(question) between 1 and 1000),
  answer text not null default '' check (length(answer) <= 2000),
  created_at timestamptz not null default now(),
  answered_at timestamptz
);
create index enquiries_seller on enquiries(seller_id, created_at desc);
create index enquiries_buyer on enquiries(buyer_id, created_at desc);
create index enquiries_product on enquiries(product_id) where answered_at is not null;
