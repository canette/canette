import { betterAuth } from "better-auth"
import { Pool } from "pg"
import { coreAuthOptions, oidcEnforce } from "./options"

export { emailProviderConfigured } from "./options"

const pool = new Pool({ connectionString: process.env.DATABASE_URL })

export const auth = betterAuth({
  ...coreAuthOptions,
  database: pool,
  secret: process.env.BETTER_AUTH_SECRET,
  trustedOrigins: [process.env.UI_URL ?? "http://localhost:3000"],
  socialProviders: {
    ...(process.env.GITHUB_CLIENT_ID && !oidcEnforce
      ? {
          github: {
            clientId: process.env.GITHUB_CLIENT_ID,
            clientSecret: process.env.GITHUB_CLIENT_SECRET!,
          },
        }
      : {}),
    ...(process.env.GOOGLE_CLIENT_ID && !oidcEnforce
      ? {
          google: {
            clientId: process.env.GOOGLE_CLIENT_ID,
            clientSecret: process.env.GOOGLE_CLIENT_SECRET!,
          },
        }
      : {}),
  },
  databaseHooks: {
    user: {
      create: {
        after: async (user) => {
          // Promote the first registered user to admin. The UPDATE alone
          // doesn't stop two concurrent sign-ups from both being promoted:
          // under READ COMMITTED they update different rows, and neither's
          // NOT EXISTS sees the other's uncommitted promotion. The advisory
          // lock serializes the check, so the second one sees the first admin.
          const client = await pool.connect()
          try {
            await client.query("BEGIN")
            await client.query("SELECT pg_advisory_xact_lock(hashtext('canette.first_admin'))")
            await client.query(
              `UPDATE "user" SET role = 'admin' WHERE id = $1 AND NOT EXISTS (SELECT 1 FROM "user" WHERE role = 'admin')`,
              [user.id],
            )
            await client.query("COMMIT")
          } catch (err) {
            await client.query("ROLLBACK").catch(() => {})
            throw err
          } finally {
            client.release()
          }

          // Auto-create a personal team for every new user.
          const teamId = crypto.randomUUID()
          await pool.query(
            `INSERT INTO teams (id, name, is_personal, owner_id, created_at, updated_at)
             VALUES ($1, $2, TRUE, $3, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`,
            [teamId, `${user.name}'s team`, user.id],
          )
          await pool.query(
            `INSERT INTO team_members (id, team_id, user_id, created_at)
             VALUES ($1, $2, $3, CURRENT_TIMESTAMP)`,
            [crypto.randomUUID(), teamId, user.id],
          )
        },
      },
    },
  },
})

type _Session = typeof auth.$Infer.Session
export type Session = {
  session: _Session["session"]
  user: _Session["user"] & { role: string }
}
