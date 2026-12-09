export const tlsModes = ["disable", "require", "verify-ca", "verify-full"];

export const tlsLabels: Record<string, string> = {
  disable: "Disabled",
  require: "Required",
  "verify-ca": "Verify CA",
  "verify-full": "Verify full",
};

export const tlsDescriptions: Record<string, string> = {
  disable:
    "Traffic is sent in plaintext and may be visible to other systems on the network.",
  require:
    "Traffic is encrypted. The server certificate and identity remain unverified.",
  "verify-ca":
    "The certificate chain must be trusted. The server identity remains unverified.",
  "verify-full": "The server certificate and server identity must be verified.",
};
