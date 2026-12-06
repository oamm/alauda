module.exports = {
  root: true,
  env: { browser: true, node: true, es2022: true },
  extends: ["eslint:recommended"],
  parserOptions: { ecmaVersion: "latest", sourceType: "module" },
  ignorePatterns: ["dist/", "node_modules/"],
  overrides: [
    {
      files: ["*.ts", "*.tsx", "**/*.ts", "**/*.tsx"],
      parser: "@typescript-eslint/parser",
      rules: {
        // TypeScript checks declaration references and unused locals and arguments.
        "no-undef": "off",
        "no-unused-vars": "off",
      },
    },
  ],
};
