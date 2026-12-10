-- 人工回滚参考（runner 不自动执行）：恢复前需确认鉴权链路已回退到 exec_agent.token_hash。
DROP TABLE IF EXISTS exec_agent_token;
