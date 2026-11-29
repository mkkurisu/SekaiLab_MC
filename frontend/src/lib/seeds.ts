export interface SeedPreset {
  id: string;
  seed: string;
  emoji: string;
  accent: string;
  nameTr: string;
  nameEn: string;
  descTr: string;
  descEn: string;
}

export const SEED_PRESETS: SeedPreset[] = [
  {
    id: 'random',
    seed: '',
    emoji: '🎲',
    accent: 'border-white/15 bg-slate-900/60',
    nameTr: 'Rastgele Dünya',
    nameEn: 'Random World',
    descTr: 'Her seferinde yeni rastgele harita üret',
    descEn: 'Generate a fresh random seed',
  },
  {
    id: 'cherry-grove',
    seed: '5890866665536842607',
    emoji: '🌸',
    accent: 'border-pink-500/35 bg-pink-500/10',
    nameTr: 'Kiraz Çiçeği Korusu',
    nameEn: 'Cherry Grove',
    descTr: 'Resmi şablon: dağlık kiraz ormanı ve yakında Trail Ruins',
    descEn: 'Official template: scenic Cherry Grove & nearby Trail Ruins',
  },
  {
    id: 'pale-garden',
    seed: '-7970416755180496706',
    emoji: '🌫️',
    accent: 'border-slate-400/40 bg-slate-500/15',
    nameTr: 'Soluk Bahçe',
    nameEn: 'Pale Garden',
    descTr: 'Doğrudan Soluk Bahçe başlangıcı; Trial Chamber ve Antik Şehir yakın',
    descEn: 'Direct Pale Garden spawn near Trial Chamber & Ancient City',
  },
  {
    id: 'coastal-village',
    seed: '-1251937210',
    emoji: '🏝️',
    accent: 'border-cyan-500/35 bg-cyan-500/10',
    nameTr: 'Sahil Koyu & Köy',
    nameEn: 'Coastal Village',
    descTr: 'Resmi şablon: ılık okyanus kıyısı, takımadalar ve sahil köyü',
    descEn: 'Official template: beach archipelago & coastal village',
  },
  {
    id: 'bamboo-forest',
    seed: '835314931',
    emoji: '🎋',
    accent: 'border-emerald-500/35 bg-emerald-500/10',
    nameTr: 'Bambu Ormanı',
    nameEn: 'Bamboo Forest',
    descTr: 'Resmi şablon: bambu ormanı başlangıcı ve yakında Kara Orman',
    descEn: 'Official template: bamboo jungle spawn bordered by dark forest',
  },
  {
    id: 'lush-caves',
    seed: '-1597699456',
    emoji: '🪴',
    accent: 'border-teal-500/35 bg-teal-500/10',
    nameTr: 'Yemyeşil Mağaralar',
    nameEn: 'Lush Caves',
    descTr: 'Resmi şablon: orman gölü yanında açık Lush Caves mağara girişi',
    descEn: 'Official template: forest lake with open Lush Caves cavern entrance',
  },
  {
    id: 'mangrove-swamp',
    seed: '8531363911024590720',
    emoji: '🌿',
    accent: 'border-lime-500/35 bg-lime-500/10',
    nameTr: 'Mangrov Bataklığı',
    nameEn: 'Mangrove Swamp',
    descTr: 'Resmi şablon: savan kenarında geniş mangrov bataklığı',
    descEn: 'Official template: savanna edge surrounded by vast mangrove swamp',
  },
  {
    id: 'mushroom-island',
    seed: '3903589',
    emoji: '🍄',
    accent: 'border-fuchsia-500/35 bg-fuchsia-500/10',
    nameTr: 'Mantar Adası',
    nameEn: 'Mushroom Island',
    descTr: 'Resmi şablon: güneybatısında güvenli Mushroom Fields mantar adası',
    descEn: 'Official template: island beach spawn right beside Mushroom Fields',
  },
  {
    id: 'badlands-mesa',
    seed: '288858475',
    emoji: '🏜️',
    accent: 'border-amber-500/35 bg-amber-500/10',
    nameTr: 'Çorak Topraklar (Mesa)',
    nameEn: 'Mesa Plateau',
    descTr: 'Resmi şablon: cangıl kıyısında geniş Badlands & terakota platoları',
    descEn: 'Official template: rocky jungle coast beside expansive Badlands',
  },
  {
    id: 'deep-dark',
    seed: '-6778246788154565662',
    emoji: '🦇',
    accent: 'border-violet-500/35 bg-violet-500/10',
    nameTr: 'Antik Şehir & Deep Dark',
    nameEn: 'Deep Dark',
    descTr: 'Resmi şablon: ağaçlı badlands altında Deep Dark ve Antik Şehir',
    descEn: 'Official template: wooded badlands above Deep Dark & Ancient City',
  },
];
