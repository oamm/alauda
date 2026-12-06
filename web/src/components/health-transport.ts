export const tlsModes = ["disable", "require", "verify-ca", "verify-full"];

export const tlsLabels: Record<string, string> = {
  disable: "Disabled",
  require: "Required",
  "verify-ca": "Verify CA",
  "verify-full": "Verify full",
};

export const tlsDescriptions: Record<string, string> = {
  disable:
    "This connection does not use TLS encryption. Traffic may be exposed to other systems on the network.",
  require:
    "An encrypted connection is required. Full server identity verification is not guaranteed by this mode.",
  "verify-ca":
    "The server certificate must be signed by a trusted certificate authority.",
  "verify-full": "The server certificate and server identity must be verified.",
};
