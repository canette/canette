import { afterEach, describe, it, expect } from "vitest"
import { getResourceDefaults } from "../../src/services/admin"

const VARS = ["MAX_RESOURCES_CPU", "MAX_RESOURCES_MEMORY", "MAX_RESOURCES_REPLICAS"] as const
const original = VARS.map((name) => [name, process.env[name]] as const)

function setMax(value: string | undefined) {
  for (const name of VARS) {
    if (value === undefined) delete process.env[name]
    else process.env[name] = value
  }
}

describe("getResourceDefaults max", () => {
  afterEach(() => {
    for (const [name, value] of original) {
      if (value === undefined) delete process.env[name]
      else process.env[name] = value
    }
  })

  it("falls back to the chart defaults when unset", () => {
    setMax(undefined)
    expect(getResourceDefaults().max).toEqual({ cpu: "2", memory: "4Gi", replicas: 5 })
  })

  it("returns the configured values", () => {
    process.env.MAX_RESOURCES_CPU = "8"
    process.env.MAX_RESOURCES_MEMORY = "16Gi"
    process.env.MAX_RESOURCES_REPLICAS = "10"
    expect(getResourceDefaults().max).toEqual({ cpu: "8", memory: "16Gi", replicas: 10 })
  })

  it.each(["", "0"])("treats %p as no max", (value) => {
    setMax(value)
    expect(getResourceDefaults().max).toEqual({ cpu: null, memory: null, replicas: null })
  })
})
