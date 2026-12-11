-- The repository's canette.yaml as the build found it (#404), kept apart from
-- canette_config, which the builder sets to the stored config with this file
-- layered over it. A redeploy runs no build: it copies this column from the
-- deployment it redeploys, takes canette_config from the app's current stored
-- config, and the controller layers the one over the other again. Null when the
-- repository had no canette.yaml, for image apps, and for deployments built
-- before this column existed. Only added, so the previous release keeps
-- working while the upgrade rolls out.
ALTER TABLE deployments ADD COLUMN repo_canette_config TEXT;
