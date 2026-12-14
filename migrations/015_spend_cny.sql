-- 用户费用额度。默认每天 0.5 元、总额 1 元。0 表示不限制。
ALTER TABLE admin_users ADD COLUMN IF NOT EXISTS daily_spend_limit DOUBLE PRECISION NOT NULL DEFAULT 0.5;
ALTER TABLE admin_users ADD COLUMN IF NOT EXISTS total_spend_limit DOUBLE PRECISION NOT NULL DEFAULT 1;

-- 已有售价按 1 美元 = 7.2 人民币换成人民币。之后新价格按人民币填写。
UPDATE model_prices SET
    input_price = input_price * 7.2,
    output_price = output_price * 7.2,
    cached_input_price = cached_input_price * 7.2,
    cache_write_price = cache_write_price * 7.2,
    reasoning_price = reasoning_price * 7.2,
    currency = 'CNY'
WHERE currency IS NULL OR currency = '' OR currency = 'USD';

UPDATE usage_records SET
    cost = cost * 7.2,
    cached_input_cost = cached_input_cost * 7.2,
    cache_write_cost = cache_write_cost * 7.2,
    reasoning_cost = reasoning_cost * 7.2
WHERE cost IS NOT NULL;

UPDATE model_upstream_costs SET
    input_cost = input_cost * 7.2,
    cached_input_cost = cached_input_cost * 7.2,
    output_cost = output_cost * 7.2,
    currency = 'CNY'
WHERE currency = 'USD';
