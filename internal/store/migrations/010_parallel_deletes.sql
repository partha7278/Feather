-- How many delete statements a run keeps in flight at once. The default is the
-- same as config.DefaultParallelDeletes, so existing configs get it too.
ALTER TABLE job_configs ADD COLUMN parallel_deletes INTEGER NOT NULL DEFAULT 4;
