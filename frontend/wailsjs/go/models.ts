export namespace main {
	
	export class EnvStatus {
	    qqMusicRunning: boolean;
	    pid: number;
	    exePath: string;
	    exeDir: string;
	    injectorPath: string;
	    elevated: boolean;
	    error: string;
	
	    static createFrom(source: any = {}) {
	        return new EnvStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.qqMusicRunning = source["qqMusicRunning"];
	        this.pid = source["pid"];
	        this.exePath = source["exePath"];
	        this.exeDir = source["exeDir"];
	        this.injectorPath = source["injectorPath"];
	        this.elevated = source["elevated"];
	        this.error = source["error"];
	    }
	}
	export class FileItem {
	    id: string;
	    path: string;
	    name: string;
	    size: number;
	    targetExt: string;
	    status: string;
	    message: string;
	    output: string;
	    elapsed: string;
	
	    static createFrom(source: any = {}) {
	        return new FileItem(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.path = source["path"];
	        this.name = source["name"];
	        this.size = source["size"];
	        this.targetExt = source["targetExt"];
	        this.status = source["status"];
	        this.message = source["message"];
	        this.output = source["output"];
	        this.elapsed = source["elapsed"];
	    }
	}
	export class ProbeInfo {
	    ok: boolean;
	    arch: string;
	    pointerSize: number;
	    moduleBase: string;
	    functions: Record<string, string>;
	    missing: string[];
	    message: string;
	
	    static createFrom(source: any = {}) {
	        return new ProbeInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.ok = source["ok"];
	        this.arch = source["arch"];
	        this.pointerSize = source["pointerSize"];
	        this.moduleBase = source["moduleBase"];
	        this.functions = source["functions"];
	        this.missing = source["missing"];
	        this.message = source["message"];
	    }
	}
	export class StartRequest {
	    outputDir: string;
	    overwrite: boolean;
	
	    static createFrom(source: any = {}) {
	        return new StartRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.outputDir = source["outputDir"];
	        this.overwrite = source["overwrite"];
	    }
	}

}

