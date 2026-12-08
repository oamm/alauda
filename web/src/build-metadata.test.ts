import { expect, it } from "vitest";
import cases from "../../internal/buildinfo/identity-cases.json";
import { buildMetadata } from "../build-metadata";
for (const example of cases) {
  it("matches the Core build identity contract: " + example.name, () => {
    expect(buildMetadata("0.11.1", example.input)).toMatchObject(
      example.expected,
    );
  });
}
it("omits unavailable or unsafe provenance", () => {
  const build = buildMetadata("0.11.1", {
    BUILD_COMMIT: "private-value",
    BUILD_BRANCH: "bad\nbranch",
    BUILD_DATE: "filesystem-path",
    BUILD_MODIFIED: "unknown",
  });
  expect(build.commit).toBeUndefined();
  expect(build.branch).toBeUndefined();
  expect(build.buildDate).toBeUndefined();
  expect(build.modified).toBeUndefined();
});
