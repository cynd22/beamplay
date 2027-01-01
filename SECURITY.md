# Security

Please do not open a public issue for something that could harm a user before it is fixed.

On GitHub, use [Report a vulnerability](https://docs.github.com/en/code-security/how-tos/report-and-fix-vulnerabilities/report-privately)
under **Security and quality** to contact the maintainers privately. If the button is
missing, open an issue asking only for a private contact. Leave out all details of the
problem until you have a private channel.

In private, say what an attacker could do, how to reproduce it, and which version you used
(`beamplay/beamplay version`). This is one person's project, so an answer can take some
days. Only the newest version gets fixes.

What matters most here:

- **The optional [console service](docs/console-service.md).** It logs your account in on
  one text console without a password. Read
  [what installing it grants](docs/console-service.md#what-installing-grants).
- **Video, subtitle and font files** are read by FFmpeg, libass and FreeType as your user.
  Crashes inside those belong to their projects; tell us too if beamplay makes one worse.
- **Problem reports.** If `beamplay report` lets a name through that it should have
  withheld, treat that as a security problem.
