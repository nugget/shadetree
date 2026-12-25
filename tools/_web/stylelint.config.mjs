import stylelint from 'stylelint';
import recommended from 'stylelint-config-recommended';

// The template and browser modules supply these values at runtime. Check
// both ends of every other property across the shared and view sheets,
// including var() references with fallbacks that can hide misspellings.
const ruleName = 'shadetree/custom-properties';
const references = value => value.matchAll(/\bvar\(\s*(--[\w-]+)/g);
const properties = stylelint.createPlugin(ruleName, () => (root, result) => {
  const declared = new Set([
    '--accent', '--on-accent', '--vehicle-color', '--swatch',
    '--fill', '--text', '--meta', '--amount', '--sample', '--lamp-tracks',
  ]);
  const used = new Set();
  for (const sheet of [root, ...result.stylelint.referenceRoots]) {
    sheet.walkDecls(({prop, value}) => {
      if (prop.startsWith('--')) declared.add(prop);
      for (const [, name] of references(value)) used.add(name);
    });
  }
  root.walkDecls(node => {
    const report = message => stylelint.utils.report({ruleName, result, node, message});
    if (node.prop.startsWith('--') && !used.has(node.prop)) report('Unused ' + node.prop);
    for (const [, name] of references(node.value)) {
      if (!declared.has(name)) report('Unknown ' + name);
    }
  });
});

export default {
  ...recommended,
  plugins: [properties],
  referenceFiles: ['../../internal/api/{app,signin}/**/*.css'],
  rules: {
    ...recommended.rules,
    'selector-max-id': 0,
    // Icons opt in through .icon. Leave chart and document SVGs alone.
    'selector-disallowed-list': [/(^|[\s>~+,(])svg\b/i],
    'value-type-custom-property-required-list': [['color'], {
      ignoreValues: ['transparent', 'currentColor', 'Highlight'],
      ignoreFunctions: {color: ['color-mix']},
    }],
    [ruleName]: true,
  },
};
