# What you do on GitHub, so that only Mabuchii releases

Nothing of this is done yet. Do steps 1 to 4 first, then let Mabuchii make **one release** with its key. Only then steps 6 to 8: before that, nobody could release any more. The names on the website may differ a little.

## First: Mabuchii gets a key of its own

1. **The organisation has to allow deploy keys.** Today it does not. github.com, organisation **ofamtools**, **Settings**, **Deploy keys**: enable, **Save**. This holds for all repos of the organisation.
2. **Make the key**, on the Studio. It has no password, because Mabuchii uses it alone:
   ```bash
   mkdir -p ~/.config/mabuchii/keys
   ssh-keygen -t ed25519 -N "" -C "mabu release" -f ~/.config/mabuchii/keys/mabuchii
   pbcopy < ~/.config/mabuchii/keys/mabuchii.pub
   ```
3. **Give GitHub the public half.** Repo **ofamtools/mabuchii**, **Settings**, **Deploy keys**, **Add deploy key**. Title `Mabuchii on the Studio`, paste, tick **Allow write access**, **Add key**.
4. **Tell Mabuchii.** Repos page, repo gemini-neon, `e`, field **Key for Pushing**: `~/.config/mabuchii/keys/mabuchii`
5. **Wait for one release by Mabuchii.**

## Then: nobody else

6. **Rule for main.** Repo, **Settings**, **Rules**, **Rulesets**, **New ruleset**, **New branch ruleset**.
   - Name: `main: only Mabuchii`. Enforcement status: **Active**.
   - Bypass list: **Add bypass**, **Deploy keys**. Nobody else, no admins either.
   - Target branches: **Add target**, **Include default branch**.
   - Tick **Restrict updates**, **Restrict deletions** and **Block force pushes**, and nothing else. **Create**.
7. **Rule for versions.** **New ruleset**, **New tag ruleset**.
   - Name: `versions: only Mabuchii`. **Active**. The same bypass list.
   - Target tags: **Add target**, **Include by pattern**: `v*`
   - Tick **Restrict creations**, **Restrict updates** and **Restrict deletions**. **Create**.
8. **Try it** with your own login, in any clone. This must be refused:
   ```bash
   git push origin HEAD:refs/tags/v0.0.0-try
   ```
   If it goes through, the rule does not work: `git push origin :refs/tags/v0.0.0-try` takes the tag away again.

From then on your own `git push` to main is refused too, and so is merging a pull request on the website.

## Off again, or in a hurry

- **Off:** **Rules**, **Rulesets**, open each of the two, Enforcement status **Disabled**, **Save changes**. At once everything is as before.
- **A release has to go out and Mabuchii is broken:** push once with its key.
  ```bash
  GIT_SSH_COMMAND="ssh -i ~/.config/mabuchii/keys/mabuchii -o IdentitiesOnly=yes" git push --atomic origin HEAD:main vX.Y.Z
  ```

The rule stops an agent that makes a mistake. Agents run as your user and can read the key, so it does not stop one that wants to get past it.
