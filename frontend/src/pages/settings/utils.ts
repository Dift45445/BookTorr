export function fmtReleaseDate(value?: string): string {
  if (!value) return '';
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return value;
  return date.toLocaleDateString('ru-RU', {day: '2-digit', month: 'short', year: 'numeric'});
}

export function safeAppLabel(
  apps: Array<{packageName?: string; label?: string}>,
  pkg: string,
): string {
  const found = apps.find((app) => app && app.packageName === pkg);
  return found && found.label ? found.label : pkg;
}

export function packageOptions(
  apps: Array<{packageName?: string; label?: string; recommended?: boolean}>,
): Array<{value: string; content: string}> {
  return [{value: '__ask__', content: 'Спрашивать каждый раз'}].concat(
    apps
      .filter(
        (app, index, list) =>
          app &&
          typeof app.packageName === 'string' &&
          app.packageName !== '' &&
          list.findIndex((candidate) => candidate.packageName === app.packageName) === index,
      )
      .map((app) => ({
        value: app.packageName as string,
        content: (app.recommended ? app.label + ' (рекомендуется)' : app.label) || app.packageName || '',
      })),
  );
}
