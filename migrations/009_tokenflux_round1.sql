-- TokenFlux round1: allow volcengine speech providers and keep protocol lists flexible.
ALTER TABLE providers DROP CONSTRAINT IF EXISTS providers_family;
ALTER TABLE providers ADD CONSTRAINT providers_family CHECK (protocol_family IN ('openai', 'anthropic', 'volcengine'));
