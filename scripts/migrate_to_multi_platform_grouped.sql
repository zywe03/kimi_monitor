-- BalanceScope 老库一次性迁移：按明确的 Token ID 分组。
-- 1. 备份并停服。2. 只编辑下面的 INSERT 分组。3. 用 psql -v ON_ERROR_STOP=1 执行。
-- account_id 是新建的本地账号 ID，建议使用该组最小 Token ID；每个 Token 必须且只能出现一次。
-- 示例：Token 1、3、6 属于同一账号，Token 2 属于另一账号：
-- VALUES (1, ARRAY[1, 3, 6]::bigint[]), (2, ARRAY[2]::bigint[]);

BEGIN;

CREATE TEMP TABLE migration_account_groups (
    account_id BIGINT PRIMARY KEY,
    token_ids BIGINT[] NOT NULL
) ON COMMIT DROP;

-- >>> 唯一需要修改的位置：删除示例并填入真实分组。所有旧 Token 都必须列出。 <<<
INSERT INTO migration_account_groups (account_id, token_ids)
VALUES (1, ARRAY[1]::BIGINT[]),
       (2, ARRAY[2]::BIGINT[]),
       (3, ARRAY[3]::BIGINT[]),
       (4, ARRAY[4]::BIGINT[]),
       (5, ARRAY[5]::BIGINT[]),
       (6, ARRAY[6, 7, 8, 9, 10]::BIGINT[]);

-- 前置检查：只允许在尚未迁移的旧结构上执行。
DO $$
BEGIN
    IF to_regclass('accounts') IS NOT NULL THEN
        RAISE EXCEPTION 'accounts 已存在，请勿重复执行';
    END IF;
    IF to_regclass('tokens') IS NULL OR to_regclass('balance_records') IS NULL OR to_regclass('notification_parts') IS NULL THEN
        RAISE EXCEPTION '缺少旧版 tokens、balance_records 或 notification_parts 表';
    END IF;
    IF EXISTS (SELECT 1 FROM migration_account_groups WHERE account_id <= 0 OR token_ids = '{}') THEN
        RAISE EXCEPTION 'account_id 必须为正数，token_ids 不能为空';
    END IF;
    IF EXISTS (
        SELECT token_id FROM (
            SELECT unnest(token_ids) AS token_id FROM migration_account_groups
        ) members GROUP BY token_id HAVING count(*) > 1
    ) THEN
        RAISE EXCEPTION '同一个 Token 出现在多个账号分组中';
    END IF;
    IF EXISTS (
        SELECT 1 FROM tokens t
        WHERE NOT EXISTS (
            SELECT 1 FROM migration_account_groups g WHERE t.id = ANY(g.token_ids)
        )
    ) THEN
        RAISE EXCEPTION '仍有 Token 未分组；请补齐后再执行';
    END IF;
    IF EXISTS (
        SELECT 1 FROM migration_account_groups g
        WHERE NOT EXISTS (SELECT 1 FROM tokens t WHERE t.id = ANY(g.token_ids))
    ) THEN
        RAISE EXCEPTION '分组中包含不存在的 Token ID';
    END IF;
END
$$;

LOCK TABLE tokens, balance_records, notification_parts IN ACCESS EXCLUSIVE MODE;

-- 删除旧 token_id -> tokens.id 外键，名称由数据库实际约束决定。
DO $$
DECLARE fk_name NAME;
BEGIN
    FOR fk_name IN
        SELECT c.conname
        FROM pg_constraint c
        JOIN pg_attribute a ON a.attrelid = c.conrelid AND a.attnum = ANY(c.conkey)
        WHERE c.conrelid = 'balance_records'::regclass
          AND c.confrelid = 'tokens'::regclass
          AND c.contype = 'f' AND a.attname = 'token_id'
    LOOP
        EXECUTE format('ALTER TABLE balance_records DROP CONSTRAINT %I', fk_name);
    END LOOP;
END
$$;

CREATE TABLE accounts (
    id BIGSERIAL PRIMARY KEY,
    platform TEXT NOT NULL CONSTRAINT chk_accounts_platform CHECK (platform IN ('kimi', 'deepseek')),
    name TEXT NOT NULL,
    remark TEXT NOT NULL DEFAULT '',
    created_at BIGINT NOT NULL,
    monitoring_enabled BOOLEAN NOT NULL,
    archived_at BIGINT,
    merged_into_account_id BIGINT,
    CONSTRAINT fk_accounts_merged_into_account
        FOREIGN KEY (merged_into_account_id) REFERENCES accounts(id)
);
CREATE UNIQUE INDEX idx_accounts_platform_name
    ON accounts (platform, name) WHERE archived_at IS NULL;

ALTER TABLE tokens
    ADD COLUMN account_id BIGINT,
    ADD COLUMN archived_at BIGINT,
    ALTER COLUMN token_ciphertext DROP NOT NULL;

-- 账号继承该组最早的创建时间；任一旧 Token 启用则账号启用，旧备注合并保留。
INSERT INTO accounts (id, platform, name, remark, created_at, monitoring_enabled)
SELECT g.account_id, 'kimi', 'Kimi 账号 #' || g.account_id,
       coalesce(string_agg(nullif(t.remark, ''), ' / ' ORDER BY t.id), ''),
       min(t.created_at), bool_or(t.monitoring_enabled)
FROM migration_account_groups g
JOIN tokens t ON t.id = ANY(g.token_ids)
GROUP BY g.account_id;

WITH members AS (
    SELECT account_id, unnest(token_ids) AS token_id FROM migration_account_groups
)
UPDATE tokens t SET account_id = m.account_id FROM members m WHERE t.id = m.token_id;

ALTER TABLE tokens
    ALTER COLUMN account_id SET NOT NULL,
    ADD CONSTRAINT fk_tokens_account FOREIGN KEY (account_id) REFERENCES accounts(id)
        ON UPDATE RESTRICT ON DELETE RESTRICT;
CREATE INDEX idx_tokens_account_id ON tokens (account_id);

ALTER TABLE balance_records RENAME COLUMN token_id TO source_key_id;
DROP INDEX IF EXISTS idx_balance_records_latest_success;
DROP INDEX IF EXISTS idx_balance_records_latest;
ALTER TABLE balance_records
    ALTER COLUMN source_key_id DROP NOT NULL,
    ADD COLUMN account_id BIGINT,
    ADD COLUMN currency TEXT,
    ADD COLUMN is_available BOOLEAN;

-- 历史归属按确认的分组回填；旧 Kimi 的 is_available 保持未知。
UPDATE balance_records b SET account_id = t.account_id
FROM tokens t WHERE b.source_key_id = t.id;
UPDATE balance_records SET currency = 'CNY' WHERE error = '';
UPDATE balance_records SET is_available = NULL;

-- 同一账号同一轮曾按多个 Key 各存一份余额。保留最后写入的成功快照，其余仅标记为历史重复，
-- 不改金额、不删行，但不再参与消耗计算，避免重复或虚假的余额下降。
WITH ranked AS (
    SELECT id, row_number() OVER (
        PARTITION BY account_id, currency, checked_at ORDER BY id DESC
    ) AS position
    FROM balance_records WHERE error = ''
)
UPDATE balance_records b
SET error = '历史同账号同轮重复快照：迁移时仅保留最后写入记录参与估算'
FROM ranked r WHERE b.id = r.id AND r.position > 1;

ALTER TABLE balance_records
    ALTER COLUMN account_id SET NOT NULL,
    ADD CONSTRAINT fk_balance_records_account FOREIGN KEY (account_id) REFERENCES accounts(id)
        ON UPDATE RESTRICT ON DELETE RESTRICT,
    ADD CONSTRAINT fk_balance_records_source_key FOREIGN KEY (source_key_id) REFERENCES tokens(id)
        ON UPDATE RESTRICT ON DELETE SET NULL;
CREATE INDEX idx_balance_records_latest ON balance_records (account_id, id DESC);
CREATE INDEX idx_balance_records_latest_success
    ON balance_records (account_id, currency, id DESC) WHERE error = '';
CREATE INDEX idx_balance_records_source_key_id ON balance_records (source_key_id);

ALTER TABLE notification_parts ADD COLUMN platform TEXT NOT NULL DEFAULT 'kimi';
CREATE INDEX idx_notification_platform_id ON notification_parts (platform, id DESC);

SELECT setval(pg_get_serial_sequence('accounts', 'id'), coalesce(max(id), 1), max(id) IS NOT NULL)
FROM accounts;

DO $$
DECLARE
    old_tokens BIGINT;
    new_accounts BIGINT;
    snapshots BIGINT;
    duplicates BIGINT;
BEGIN
    SELECT count(*) INTO old_tokens FROM tokens;
    SELECT count(*) INTO new_accounts FROM accounts;
    IF old_tokens = 0 AND (SELECT count(*) FROM migration_account_groups) > 0 THEN
        RAISE EXCEPTION '空库不应提供账号分组';
    END IF;
    IF EXISTS (
        SELECT 1 FROM balance_records b JOIN tokens t ON t.id = b.source_key_id
        WHERE b.account_id IS DISTINCT FROM t.account_id
    ) THEN
        RAISE EXCEPTION '历史快照账号归属校验失败';
    END IF;
    IF EXISTS (
        SELECT 1 FROM balance_records WHERE error = ''
        GROUP BY account_id, currency, checked_at HAVING count(*) > 1
    ) THEN
        RAISE EXCEPTION '仍存在同账号同币种同轮重复成功快照';
    END IF;
    SELECT count(*) INTO snapshots FROM balance_records;
    SELECT count(*) INTO duplicates FROM balance_records WHERE error LIKE '历史同账号同轮重复快照%';
    RAISE NOTICE '迁移完成：% 个 Token 归入 % 个账号，共 % 条历史快照；标记 % 条同轮重复快照。',
        old_tokens, new_accounts, snapshots, duplicates;
END
$$;

COMMIT;
