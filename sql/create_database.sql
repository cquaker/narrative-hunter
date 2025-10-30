-- 创建 narrative_hunter 数据库（在默认 postgres 数据库上执行）
CREATE DATABASE narrative_hunter
  WITH
    OWNER = postgres
    ENCODING = 'UTF8'
    LC_COLLATE = 'en_US.UTF-8'
    LC_CTYPE = 'en_US.UTF-8'
    TEMPLATE = template0;
