import type { CSSProperties } from "react";

/** A rectangle in screenshot pixels. Screenshots are 1500x900. */
export type Crop = [x: number, y: number, width: number, height: number];

export const shotUrl = (name: string) => `${import.meta.env.BASE_URL}screenshots/${name}.webp`;

type Props = {
  name: string;
  alt: string;
  /** Region shown on wide screens. Omit for the whole screenshot. */
  crop?: Crop;
  /** Region shown on phones, so the text stays readable. */
  phone: Crop;
  priority?: boolean;
};

const FULL: Crop = [0, 0, 1500, 900];

export function Shot({ name, alt, crop = FULL, phone, priority }: Props) {
  const [x, y, w, h] = crop;
  const [px, py, pw, ph] = phone;
  const style = { "--x": x, "--y": y, "--w": w, "--h": h, "--px": px, "--py": py, "--pw": pw, "--ph": ph } as CSSProperties;
  return (
    <div className="shot" style={style}>
      <img
        src={shotUrl(name)}
        alt={alt}
        width={1500}
        height={900}
        loading={priority ? "eager" : "lazy"}
        fetchPriority={priority ? "high" : "auto"}
        decoding="async"
      />
    </div>
  );
}
