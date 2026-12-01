-- 95-258: 사업의 사이트별 방문 진행률 집계(활동의 사이트·방법 조회)용 인덱스. 멱등.
CREATE INDEX IF NOT EXISTS ix_sa_site ON sales_activities(sales_id, site_customer_id, activity_method);
