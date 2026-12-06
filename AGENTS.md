# DoraRead delivery

- Develop updates on a feature branch and preserve unrelated work in the checkout.
- When an authorized update is complete and its relevant checks pass, create or update a PR and merge it into `main` without asking for another confirmation. The user has authorized this delivery flow for future updates to this project.
- Merge through GitHub PRs. Do not directly push, force-push, delete, or rewrite a remote `master` branch.
- A push to `main` runs `.github/workflows/release.yml`. Follow the deployment to completion and verify that the CVM reports the merged commit before reporting the update as deployed.
- Keep CVM addresses, credentials, proxy subscriptions, user documents, attachments and databases out of Git and build artifacts. Store deployment addresses in Actions secrets and runtime credentials on the CVM.
- Preserve the CVM's private configuration and database during releases. Roll back code on failed health checks; never restore an older database as part of a code rollback.
- The privileged release receiver is installed separately from application releases. Changes to it require testing and installation through the existing administrator connection before enabling a workflow that depends on those changes.
- Update and validate the local desktop package when the task requests an App update. Preserve its user data, login storage and linked local files.
