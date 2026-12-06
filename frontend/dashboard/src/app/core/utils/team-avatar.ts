export interface TeamAvatarSource {
    id: string;
    name: string;
    logo_url?: string;
}

const AVATAR_PALETTES: readonly { background: string; foreground: string }[] = [
    { background: '#DCFCE7', foreground: '#065F46' },
    { background: '#DBEAFE', foreground: '#1E3A8A' },
    { background: '#FCE7F3', foreground: '#9D174D' },
    { background: '#FEF3C7', foreground: '#92400E' },
    { background: '#E0E7FF', foreground: '#3730A3' }
];

export function teamLogoUrl(team: TeamAvatarSource | null): string {
    if (!team) {
        return generateInitialsAvatar({ id: 'team', name: 'Team' });
    }
    if (team.logo_url) {
        return team.logo_url;
    }
    return generateInitialsAvatar(team);
}

function generateInitialsAvatar(team: TeamAvatarSource): string {
    const initials = teamInitials(team.name);
    const palette = paletteFromSeed(team.id || team.name || 'team');
    const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="28" height="28" viewBox="0 0 28 28" role="img" aria-label="${escapeXml(team.name || 'Team')}"><rect width="28" height="28" rx="6" fill="${palette.background}"/><text x="14" y="19" text-anchor="middle" font-family="Inter,Segoe UI,Arial,sans-serif" font-size="11" font-weight="700" fill="${palette.foreground}">${escapeXml(initials)}</text></svg>`;
    return `data:image/svg+xml;utf8,${encodeURIComponent(svg)}`;
}

function teamInitials(name: string): string {
    const trimmed = (name || '').trim();
    if (!trimmed) {
        return 'T';
    }
    const parts = trimmed.split(/\s+/).filter(Boolean);
    if (parts.length === 1) {
        return parts[0].slice(0, 2).toUpperCase();
    }
    return `${parts[0].charAt(0)}${parts[1].charAt(0)}`.toUpperCase();
}

function paletteFromSeed(seed: string): { background: string; foreground: string } {
    let hash = 0;
    for (let i = 0; i < seed.length; i++) {
        hash = (hash << 5) - hash + seed.charCodeAt(i);
        hash |= 0;
    }
    return AVATAR_PALETTES[Math.abs(hash) % AVATAR_PALETTES.length];
}

function escapeXml(value: string): string {
    return value.replace(/[&<>"']/g, (ch) => {
        switch (ch) {
            case '&':
                return '&amp;';
            case '<':
                return '&lt;';
            case '>':
                return '&gt;';
            case '"':
                return '&quot;';
            case "'":
                return '&#39;';
            default:
                return ch;
        }
    });
}
