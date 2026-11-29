const fs = require('fs');
const s = fs.readFileSync('src/App.tsx', 'utf8');
const lines = s.split('\n');
const line = lines[133];
console.log('Line 134 raw:', JSON.stringify(line));
console.log('Line 134 chars:', [...line].map(c => c.charCodeAt(0)).join(','));
