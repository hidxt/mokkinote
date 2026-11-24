import { RotateCcw, Sparkles } from "lucide-react";
import { type PointerEvent, useEffect, useRef, useState } from "react";
import * as THREE from "three";
import type { NiannianParticleDensity } from "@/api/niannian";
import { useT } from "@/i18n";

export interface PhotoParticleCanvasProps {
  photoUrl?: string | null;
  density?: NiannianParticleDensity;
  diaryMode?: boolean;
}

const DENSITY_BUDGET: Record<NiannianParticleDensity, number> = {
  low: 15000,
  medium: 26000,
  high: 38000,
};

const VERTEX_SHADER = `
  attribute vec3 aScatterPos;
  attribute vec3 aColor;
  attribute float aSize;
  attribute float aPhase;

  uniform float uTime;
  uniform float uDisperse;
  uniform float uDiaryDim;
  uniform float uPixelRatio;

  varying vec3 vColor;
  varying float vAlpha;

  void main() {
    float wave = sin(uTime * 0.85 + aPhase) * 0.045;
    vec3 assembled = position + vec3(0.0, 0.0, wave);
    vec3 dispersed = aScatterPos + vec3(
      sin(uTime * 0.45 + aPhase * 1.3) * 0.18,
      cos(uTime * 0.38 + aPhase * 0.9) * 0.18,
      sin(uTime * 0.52 + aPhase * 1.7) * 0.22
    );

    float mixAmt = clamp(uDisperse + uDiaryDim * 0.26, 0.0, 1.0);
    vec3 pos = mix(assembled, dispersed, mixAmt);

    vec4 mvPosition = modelViewMatrix * vec4(pos, 1.0);
    gl_Position = projectionMatrix * mvPosition;

    float depthAtten = 280.0 / max(1.2, -mvPosition.z);
    float diaryBlurScale = 1.0 + uDiaryDim * 0.35;
    gl_PointSize = clamp(aSize * depthAtten * diaryBlurScale * uPixelRatio, 1.5, 22.0);

    vColor = aColor;
    vAlpha = mix(0.92, 0.42, uDiaryDim) * mix(1.0, 0.78, uDisperse * 0.5);
  }
`;

const FRAGMENT_SHADER = `
  varying vec3 vColor;
  varying float vAlpha;

  void main() {
    vec2 uv = gl_PointCoord - vec2(0.5);
    float dist = length(uv);
    if (dist > 0.5) discard;

    // Silky luminous bokeh circle with warm soft core
    float softEdge = smoothstep(0.5, 0.07, dist);
    float coreGlow = smoothstep(0.26, 0.0, dist) * 0.22;
    vec3 col = vColor + vec3(coreGlow * 1.05, coreGlow * 0.96, coreGlow * 0.82);
    gl_FragColor = vec4(col, softEdge * vAlpha);
  }
`;

function prefersReducedMotion(): boolean {
  if (typeof window === "undefined" || typeof window.matchMedia !== "function") return false;
  return window.matchMedia("(prefers-reduced-motion: reduce)").matches;
}

function buildAmbientStardustGeometry(count: number): THREE.BufferGeometry {
  const positions = new Float32Array(count * 3);
  const scatter = new Float32Array(count * 3);
  const colors = new Float32Array(count * 3);
  const sizes = new Float32Array(count);
  const phases = new Float32Array(count);

  const warmPalette = [
    [0.95, 0.88, 0.76],
    [0.85, 0.66, 0.42],
    [0.91, 0.74, 0.51],
    [0.72, 0.65, 0.58],
  ];

  for (let i = 0; i < count; i++) {
    const theta = Math.random() * Math.PI * 2;
    const phi = Math.acos(2 * Math.random() - 1);
    const radius = 1.15 + Math.pow(Math.random(), 0.7) * 2.1;

    const x = radius * Math.sin(phi) * Math.cos(theta);
    const y = radius * Math.sin(phi) * Math.sin(theta) * 0.78;
    const z = radius * Math.cos(phi) * 0.65;

    positions[i * 3] = x;
    positions[i * 3 + 1] = y;
    positions[i * 3 + 2] = z;

    scatter[i * 3] = x * 2.2 + (Math.random() - 0.5) * 1.8;
    scatter[i * 3 + 1] = y * 2.2 + (Math.random() - 0.5) * 1.8;
    scatter[i * 3 + 2] = z * 2.6 + (Math.random() - 0.5) * 2.2;

    const c = warmPalette[i % warmPalette.length]!;
    colors[i * 3] = c[0]!;
    colors[i * 3 + 1] = c[1]!;
    colors[i * 3 + 2] = c[2]!;

    sizes[i] = 0.02 + Math.random() * 0.042;
    phases[i] = Math.random() * Math.PI * 2;
  }

  const geo = new THREE.BufferGeometry();
  geo.setAttribute("position", new THREE.BufferAttribute(positions, 3));
  geo.setAttribute("aScatterPos", new THREE.BufferAttribute(scatter, 3));
  geo.setAttribute("aColor", new THREE.BufferAttribute(colors, 3));
  geo.setAttribute("aSize", new THREE.BufferAttribute(sizes, 1));
  geo.setAttribute("aPhase", new THREE.BufferAttribute(phases, 1));
  return geo;
}

async function samplePhotoToParticleGeometry(
  photoUrl: string,
  targetCount: number,
): Promise<THREE.BufferGeometry> {
  const img = await new Promise<HTMLImageElement>((resolve, reject) => {
    const el = new Image();
    el.crossOrigin = "anonymous";
    el.onload = () => resolve(el);
    el.onerror = () => reject(new Error("Image load failed"));
    el.src = photoUrl;
  });

  const aspect = Math.max(0.45, Math.min(2.2, (img.naturalWidth || 4) / (img.naturalHeight || 3)));
  const cols = Math.max(80, Math.round(Math.sqrt(targetCount * aspect)));
  const rows = Math.max(80, Math.round(targetCount / cols));

  const offscreen = document.createElement("canvas");
  offscreen.width = cols;
  offscreen.height = rows;
  const ctx = offscreen.getContext("2d", { willReadFrequently: true });
  if (!ctx) {
    throw new Error("Offscreen 2D canvas unavailable");
  }
  ctx.drawImage(img, 0, 0, cols, rows);
  const { data } = ctx.getImageData(0, 0, cols, rows);

  const ambientCount = Math.min(1800, Math.round(targetCount * 0.08));
  const photoCount = cols * rows;
  const totalCount = photoCount + ambientCount;

  const positions = new Float32Array(totalCount * 3);
  const scatter = new Float32Array(totalCount * 3);
  const colors = new Float32Array(totalCount * 3);
  const sizes = new Float32Array(totalCount);
  const phases = new Float32Array(totalCount);

  const worldHeight = 3.25;
  const worldWidth = worldHeight * aspect;

  let ptr = 0;
  for (let row = 0; row < rows; row++) {
    for (let col = 0; col < cols; col++) {
      const idx = (row * cols + col) * 4;
      const r = data[idx]! / 255;
      const g = data[idx + 1]! / 255;
      const b = data[idx + 2]! / 255;
      const a = data[idx + 3]! / 255;

      const luminance = 0.299 * r + 0.587 * g + 0.114 * b;
      const nx = (col / Math.max(1, cols - 1) - 0.5) * worldWidth;
      const ny = (0.5 - row / Math.max(1, rows - 1)) * worldHeight;
      // Subtle luminance-driven 3D relief + gentle micro jitter
      const nz = (luminance - 0.45) * 0.62 + (Math.random() - 0.5) * 0.08;

      positions[ptr * 3] = nx + (Math.random() - 0.5) * 0.012;
      positions[ptr * 3 + 1] = ny + (Math.random() - 0.5) * 0.012;
      positions[ptr * 3 + 2] = nz;

      const angle = Math.atan2(ny, nx) + (Math.random() - 0.5) * 1.4;
      const dist = Math.hypot(nx, ny) * (1.8 + Math.random() * 1.6) + 0.6;
      scatter[ptr * 3] = Math.cos(angle) * dist;
      scatter[ptr * 3 + 1] = Math.sin(angle) * dist;
      scatter[ptr * 3 + 2] = (Math.random() - 0.5) * 3.8;

      // Slight cinematic warm lift for dark-room jewel sparkle
      colors[ptr * 3] = Math.min(1, r * 1.06 + 0.03);
      colors[ptr * 3 + 1] = Math.min(1, g * 1.04 + 0.02);
      colors[ptr * 3 + 2] = Math.min(1, b * 1.02 + 0.015);

      sizes[ptr] = a < 0.05 ? 0.001 : 0.022 + luminance * 0.024;
      phases[ptr] = Math.random() * Math.PI * 2;
      ptr++;
    }
  }

  // Surrounding warm-amber stardust halo particles
  for (let i = 0; i < ambientCount; i++) {
    const theta = Math.random() * Math.PI * 2;
    const rad = Math.max(worldWidth, worldHeight) * (0.58 + Math.random() * 0.55);
    const x = Math.cos(theta) * rad;
    const y = Math.sin(theta) * rad * 0.78;
    const z = (Math.random() - 0.5) * 2.8;

    positions[ptr * 3] = x;
    positions[ptr * 3 + 1] = y;
    positions[ptr * 3 + 2] = z;

    scatter[ptr * 3] = x * 1.6;
    scatter[ptr * 3 + 1] = y * 1.6;
    scatter[ptr * 3 + 2] = z * 1.9;

    colors[ptr * 3] = 0.89;
    colors[ptr * 3 + 1] = 0.71;
    colors[ptr * 3 + 2] = 0.48;

    sizes[ptr] = 0.014 + Math.random() * 0.026;
    phases[ptr] = Math.random() * Math.PI * 2;
    ptr++;
  }

  const geo = new THREE.BufferGeometry();
  geo.setAttribute("position", new THREE.BufferAttribute(positions, 3));
  geo.setAttribute("aScatterPos", new THREE.BufferAttribute(scatter, 3));
  geo.setAttribute("aColor", new THREE.BufferAttribute(colors, 3));
  geo.setAttribute("aSize", new THREE.BufferAttribute(sizes, 1));
  geo.setAttribute("aPhase", new THREE.BufferAttribute(phases, 1));
  return geo;
}

export function PhotoParticleCanvas({
  photoUrl,
  density = "medium",
  diaryMode = false,
}: PhotoParticleCanvasProps) {
  const t = useT();
  const hostRef = useRef<HTMLDivElement>(null);
  const [dispersed, setDispersed] = useState(false);
  const [fallbackMode, setFallbackMode] = useState<boolean>(() => prefersReducedMotion());

  // Mutable animation target refs so pointer drag & mode switches run smoothly at 60fps without React re-renders
  const targetRotRef = useRef({ x: 0, y: 0 });
  const currentRotRef = useRef({ x: 0, y: 0 });
  const targetZoomRef = useRef(4.65);
  const currentZoomRef = useRef(4.65);
  const disperseTargetRef = useRef(0);
  const diaryDimTargetRef = useRef(diaryMode ? 1 : 0);
  const dragRef = useRef<{ active: boolean; x: number; y: number } | null>(null);

  useEffect(() => {
    disperseTargetRef.current = dispersed ? 1 : 0;
  }, [dispersed]);

  useEffect(() => {
    diaryDimTargetRef.current = diaryMode ? 1 : 0;
  }, [diaryMode]);

  useEffect(() => {
    if (prefersReducedMotion()) {
      setFallbackMode(true);
      return;
    }

    const host = hostRef.current;
    if (!host) return;

    let renderer: THREE.WebGLRenderer | null = null;
    try {
      renderer = new THREE.WebGLRenderer({
        antialias: true,
        alpha: true,
        powerPreference: "high-performance",
      });
    } catch {
      setFallbackMode(true);
      return;
    }

    setFallbackMode(false);
    const width = Math.max(320, host.clientWidth || window.innerWidth);
    const height = Math.max(320, host.clientHeight || window.innerHeight);
    const pixelRatio = Math.min(window.devicePixelRatio || 1, 2);

    renderer.setPixelRatio(pixelRatio);
    renderer.setSize(width, height);
    renderer.setClearColor(0x000000, 0);
    host.innerHTML = "";
    host.appendChild(renderer.domElement);

    const scene = new THREE.Scene();
    const camera = new THREE.PerspectiveCamera(44, width / height, 0.1, 40);
    camera.position.z = currentZoomRef.current;

    const uniforms = {
      uTime: { value: 0 },
      uDisperse: { value: disperseTargetRef.current },
      uDiaryDim: { value: diaryDimTargetRef.current },
      uPixelRatio: { value: pixelRatio },
    };

    const material = new THREE.ShaderMaterial({
      uniforms,
      vertexShader: VERTEX_SHADER,
      fragmentShader: FRAGMENT_SHADER,
      transparent: true,
      depthWrite: false,
      blending: THREE.AdditiveBlending,
    });

    let activeGeometry: THREE.BufferGeometry = buildAmbientStardustGeometry(6500);
    const points = new THREE.Points(activeGeometry, material);
    scene.add(points);

    let cancelled = false;
    if (photoUrl) {
      const budget = DENSITY_BUDGET[density] ?? 26000;
      void samplePhotoToParticleGeometry(photoUrl, budget)
        .then((photoGeo) => {
          if (cancelled) {
            photoGeo.dispose();
            return;
          }
          const oldGeo = activeGeometry;
          activeGeometry = photoGeo;
          points.geometry = photoGeo;
          oldGeo.dispose();
        })
        .catch(() => {
          // Keep warm ambient stardust cloud on image decode error
        });
    }

    const handleResize = () => {
      if (!host || !renderer) return;
      const w = Math.max(320, host.clientWidth || window.innerWidth);
      const h = Math.max(320, host.clientHeight || window.innerHeight);
      camera.aspect = w / h;
      camera.updateProjectionMatrix();
      renderer.setSize(w, h);
    };
    window.addEventListener("resize", handleResize);

    const clock = new THREE.Clock();
    let rafId = 0;

    const tick = () => {
      rafId = requestAnimationFrame(tick);
      const elapsed = clock.getElapsedTime();
      uniforms.uTime.value = elapsed;

      // Smooth spring damping
      uniforms.uDisperse.value += (disperseTargetRef.current - uniforms.uDisperse.value) * 0.06;
      uniforms.uDiaryDim.value += (diaryDimTargetRef.current - uniforms.uDiaryDim.value) * 0.07;

      currentRotRef.current.x += (targetRotRef.current.x - currentRotRef.current.x) * 0.08;
      currentRotRef.current.y += (targetRotRef.current.y - currentRotRef.current.y) * 0.08;
      currentZoomRef.current += (targetZoomRef.current - currentZoomRef.current) * 0.09;

      // Gentle autonomous drift when not dragging
      const idleY = Math.sin(elapsed * 0.25) * 0.06;
      const idleX = Math.cos(elapsed * 0.18) * 0.025;
      points.rotation.y = currentRotRef.current.y + idleY;
      points.rotation.x = currentRotRef.current.x + idleX;
      camera.position.z = currentZoomRef.current;

      renderer?.render(scene, camera);
    };
    tick();

    return () => {
      cancelled = true;
      cancelAnimationFrame(rafId);
      window.removeEventListener("resize", handleResize);
      scene.remove(points);
      activeGeometry.dispose();
      material.dispose();
      renderer?.dispose();
      if (renderer?.domElement.parentNode === host) {
        host.removeChild(renderer.domElement);
      }
    };
  }, [photoUrl, density]);

  const handlePointerDown = (e: PointerEvent<HTMLDivElement>) => {
    dragRef.current = { active: true, x: e.clientX, y: e.clientY };
    e.currentTarget.setPointerCapture(e.pointerId);
  };

  const handlePointerMove = (e: PointerEvent<HTMLDivElement>) => {
    if (!dragRef.current?.active) return;
    const dx = e.clientX - dragRef.current.x;
    const dy = e.clientY - dragRef.current.y;
    dragRef.current.x = e.clientX;
    dragRef.current.y = e.clientY;
    targetRotRef.current.y = Math.max(-1.15, Math.min(1.15, targetRotRef.current.y + dx * 0.0055));
    targetRotRef.current.x = Math.max(-0.65, Math.min(0.65, targetRotRef.current.x + dy * 0.0045));
  };

  const handlePointerUp = () => {
    dragRef.current = null;
  };

  const handleWheel = (e: React.WheelEvent<HTMLDivElement>) => {
    const next = targetZoomRef.current + (e.deltaY > 0 ? 0.35 : -0.35);
    targetZoomRef.current = Math.max(2.3, Math.min(8.0, next));
  };

  const handleResetView = () => {
    targetRotRef.current = { x: 0, y: 0 };
    targetZoomRef.current = 4.65;
    setDispersed(false);
  };

  return (
    <div
      data-testid="niannian-particle-canvas"
      className="nn-particle-canvas-wrap select-none"
      onPointerDown={handlePointerDown}
      onPointerMove={handlePointerMove}
      onPointerUp={handlePointerUp}
      onWheel={handleWheel}
    >
      {fallbackMode ? (
        <div className="relative flex h-full w-full items-center justify-center overflow-hidden">
          {photoUrl ? (
            <img
              src={photoUrl}
              alt=""
              className="max-h-[70vh] max-w-[76vw] rounded-2xl object-contain transition-all duration-500"
              style={{
                filter: diaryMode ? "blur(10px) brightness(0.45)" : dispersed ? "blur(14px) opacity(0.6)" : "none",
              }}
            />
          ) : (
            <div className="nn-stardust-ring" />
          )}
        </div>
      ) : (
        <div ref={hostRef} className="h-full w-full cursor-grab active:cursor-grabbing" />
      )}

      {/* Subtle Floating Particle Controls (top-right inside stage, never blocking chat/diary) */}
      <div
        className="pointer-events-auto absolute right-4 top-3 z-20 flex items-center gap-1.5"
        onPointerDown={(e) => e.stopPropagation()}
      >
        <button
          type="button"
          onClick={() => setDispersed((v) => !v)}
          className="nn-back-link text-[12px]"
          aria-pressed={dispersed}
        >
          <Sparkles className="size-3.5" aria-hidden="true" />
          <span>{dispersed ? t("niannian.particle.assemble") : t("niannian.particle.disperse")}</span>
        </button>

        <button
          type="button"
          onClick={handleResetView}
          aria-label={t("niannian.particle.reset")}
          title={t("niannian.particle.reset")}
          className="nn-back-link px-2.5"
        >
          <RotateCcw className="size-3.5" aria-hidden="true" />
        </button>
      </div>
    </div>
  );
}
